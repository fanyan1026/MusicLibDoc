// Package trackissue 提供曲目问题列表的读写、标签映射、状态重算与重命名开关缓存。
// 仅依赖领域模型与配置快照，供扫描流程、标签编辑与 app 读模型共用。
package trackissue

import (
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

var labels = map[string]string{
	"lyric_missing":       "缺歌词",
	"lrc_orphan":          "歌词待配对",
	"lrc_wrong":           "歌词疑似错配",
	"lrc_axis_doubt":      "时间轴存疑",
	"encoding_bad":        "编码乱码",
	"lyric_too_large":     "歌词文件过大",
	"no_timeline":         "无时间轴",
	"timeline_invalid":    "时间轴异常",
	"filename_mismatch":   "歌词文件名与音频不一致",
	"tag_mismatch":        "标签不符",
	"lrc_no_title":        "歌词缺歌名",
	"lrc_meta_missing":    "歌词缺抬头",
	"bilingual_unmerged":  "双语未整理",
	"bilingual_suspect":   "疑似双语（同行混排）",
	"lyric_duplicated":    "歌词重复行",
	"traditional_text":    "繁体歌词",
	"instrumental":        "纯音乐",
	"inline_mismatch":     "内嵌歌词不一致",
	"inline_only":         "内嵌歌词待导出",
	"fake_lossless":       "疑似假无损",
	"audio_read_failed":   "音频读取失败",
	"ext_format_mismatch": "疑似扩展名与实际格式不符",
}

// Label 返回问题码对应的中文标签；未知问题码返回空串，由调用方决定是否回退到问题码。
func Label(code string) string { return labels[code] }

// List 返回曲目的类型化问题列表；没有问题时返回空切片。
func List(rec model.Track) []model.Issue {
	if rec.Issues == nil {
		return []model.Issue{}
	}
	return rec.Issues
}

// Set 写回类型化问题列表，并把 nil 归一为空切片。
func Set(rec *model.Track, issues []model.Issue) {
	if rec == nil {
		return
	}
	// nil slice 序列化成 JSON null，前端直接 t.issues.length 会崩。
	// 统一在这里归一成空数组，所有调用点都受益（含已标记/去重后清空的情况）。
	if issues == nil {
		issues = []model.Issue{}
	}
	rec.Issues = issues
}

// Extra 返回问题记录携带的扩展参数（problems[].extra 协议载荷）。
// 参数与返回值都是类型化/命名载荷：未知字段仍保留在 Issue.Extra 中。
func Extra(i model.Issue) model.NoteParams {
	if i.Extra != nil {
		if m, ok := i.Extra["extra"].(map[string]any); ok {
			return model.NoteParams(m)
		}
	}
	return model.NoteParams{}
}

var renameAudioCache struct {
	mu  sync.Mutex
	at  time.Time
	val bool
}

// renameAudioCacheTTL 控制 rename_audio_with_lrc 配置的内存缓存刷新间隔。
const renameAudioCacheTTL = 3 * time.Second

// RenameAudioOn 返回是否启用「歌词带译文时重命名音频」开关，带短 TTL 内存缓存。
func RenameAudioOn() bool {
	renameAudioCache.mu.Lock()
	defer renameAudioCache.mu.Unlock()
	if time.Since(renameAudioCache.at) < renameAudioCacheTTL {
		return renameAudioCache.val
	}
	v := store.LoadConfigSnapshot().RenameAudioWithLRC
	renameAudioCache.at = time.Now()
	renameAudioCache.val = v
	return v
}

// InvalidateRenameCache 在设置变更后同时清空时间与值，避免 3 秒窗口内读到旧值。
func InvalidateRenameCache() {
	renameAudioCache.mu.Lock()
	renameAudioCache.at = time.Time{}
	renameAudioCache.val = false
	renameAudioCache.mu.Unlock()
}

// RecomputeStatus 按问题列表、人工可见性与重命名开关重算曲目状态与 issue_count。
func RecomputeStatus(rec *model.Track) *model.Track {
	if rec == nil {
		return nil
	}
	renameOn := RenameAudioOn()
	vis := 0
	hasHigh := false
	for _, i := range List(*rec) {
		extra := Extra(i)
		if b, _ := extra["hidden"].(bool); b {
			continue
		}
		if i.Code == "instrumental" {
			continue
		}
		if i.Level == "info" {
			continue
		}
		if b, _ := extra["rename_only"].(bool); b && !renameOn {
			continue
		}
		vis++
		if i.Level == "high" {
			hasHigh = true
		}
	}
	rec.IssueCount = vis
	switch {
	case hasHigh:
		rec.Status = "bad"
	case vis > 0:
		rec.Status = "warn"
	default:
		rec.Status = "ok"
	}
	return rec
}

// Drop 从曲目问题列表中移除指定问题码。
func Drop(rec *model.Track, code string) {
	if rec == nil {
		return
	}
	// 同 dropLyricIssues：nil slice 会序列化成 null 让前端 t.issues.length 崩溃。
	keep := []model.Issue{}
	for _, i := range List(*rec) {
		if i.Code != code {
			keep = append(keep, i)
		}
	}
	Set(rec, keep)
}

// Add 追加（或替换同码）问题并重算曲目状态。
func Add(rec *model.Track, code, level, detail, fix string, extra model.NoteParams) {
	if rec == nil {
		return
	}
	Drop(rec, code)
	nested := map[string]any{}
	for k, v := range extra {
		nested[k] = v
	}
	label := labels[code]
	if label == "" {
		label = code
	}
	Set(rec, append(List(*rec), model.Issue{
		Code: code, Level: level, Detail: detail, Fix: fix,
		Extra: map[string]any{"label": label, "extra": nested},
	}))
	RecomputeStatus(rec)
}
