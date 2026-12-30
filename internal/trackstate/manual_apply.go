package trackstate

// 人工标记、联网核对与歌词比对结论重新挂回曲目：
// 只依赖模型、问题列表、签名与文件事务，供扫描与修复共用，不反向依赖流程包。

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/naming"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/trackissue"
	"github.com/fanyan1026/MusicLibDoc/internal/tracksig"
)

// manualMaxLyricReadBytes 与 fix 的歌词读取上限保持一致：超过上限按读取失败处理。
const manualMaxLyricReadBytes = 8 << 20

var lyricCodes = map[string]bool{
	"lyric_missing": true, "lrc_orphan": true, "lrc_wrong": true, "lrc_axis_doubt": true,
	"encoding_bad": true, "no_timeline": true, "timeline_invalid": true, "tag_mismatch": true,
	"lrc_no_title": true, "traditional_text": true,
}

// DropLyricIssues 清理所有与歌词相关的问题；keepInstrumental 控制是否保留纯音乐提示。
func DropLyricIssues(track *model.Track, keepInstrumental bool) {
	if track == nil {
		return
	}
	keep := []model.Issue{}
	for _, issue := range track.Issues {
		if lyricCodes[issue.Code] {
			continue
		}
		if issue.Code == "instrumental" && !keepInstrumental {
			continue
		}
		keep = append(keep, issue)
	}
	track.Issues = keep
	trackissue.RecomputeStatus(track)
}

// SetIssuesEmpty 清空问题列表并按空列表重算状态。
func SetIssuesEmpty(track *model.Track) {
	if track == nil {
		return
	}
	track.Issues = []model.Issue{}
	trackissue.RecomputeStatus(track)
}

// ApplyManual 把人工标记（纯音乐 / 非双语 / 已处理）重新挂回曲目。
func ApplyManual(rec *model.Track, manual, recManual *model.Manual) *model.Track {
	if rec == nil {
		return nil
	}
	if manual == nil {
		manual = recManual
	}
	if manual == nil || manual.Empty() {
		return rec
	}
	m := *manual
	if m.Instrumental {
		rec.Instrumental = true
		rec.InstrumentalBy = "手动标记"
		DropLyricIssues(rec, true)
		if rec.LrcPath == "" {
			if p := writeManualPlaceholder(rec); p != "" {
				rec.LrcPath = p
			}
		}
	}
	if m.NotBilingual {
		cur := manualFileSig(rec.LrcPath)
		if cur != "" && cur == m.NotBilingualSig {
			rec.NotBilingual = true
			rec.ClearNotBilingualNote()
			trackissue.Drop(rec, "bilingual_unmerged")
			trackissue.Drop(rec, "bilingual_suspect")
		} else {
			rec.NotBilingual = false
			rec.NotBilingualNote = "歌词文件已变更，「非双语」标记自动失效"
			m.ClearNotBilingual()
		}
	}
	if m.Perfect {
		cur := manualFileSig(rec.LrcPath)
		if cur != "" && cur == m.PerfectSig {
			rec.Perfect = true
			rec.ClearPerfectNote()
			SetIssuesEmpty(rec)
		} else {
			rec.Perfect = false
			rec.PerfectNote = "歌词文件已变更，已处理标记自动失效"
			m.ClearPerfect()
		}
	}
	rec.WriteManual(&m)
	return rec
}

// ApplyVerdict 把库里存的联网核对结论重新挂回 issues（歌词改过/规则变了就作废）。
func ApplyVerdict(rec *model.Track, rules string) bool {
	if rec == nil || rec.Verify == nil || rec.Verify.Status == "" {
		return false
	}
	v := rec.Verify
	if rules != "" && v.Rules != rules {
		return false
	}
	cur := manualFileSig(rec.LrcPath)
	if cur == "" || !tracksig.SameSig(v.Sig, cur) {
		return false
	}
	trackissue.Drop(rec, "lrc_wrong")
	status := v.Status
	if status != "wrong" && status != "warn" {
		return false
	}
	level := "medium"
	if status == "wrong" {
		level = "high"
	}
	detail := core.OrDefault(v.Detail, "与平台歌词内容对不上")
	trackissue.Add(rec, "lrc_wrong", level, detail, "replace_lyric",
		map[string]any{"reason": "content", "sim": v.Sim, "source": v.Source})
	return true
}

// ApplyCompare 把「已有歌词比对」的存疑结论重新挂回。
func ApplyCompare(rec *model.Track, rules string) bool {
	if rec == nil {
		return false
	}
	c := rec.Compare
	if c == nil || c.Verdict == "" {
		return false
	}
	cur := manualFileSig(rec.LrcPath)
	if cur == "" || !tracksig.SameSig(c.Sig, cur) {
		return false
	}
	trackissue.Drop(rec, "lrc_axis_doubt")
	if c.Verdict != "doubt" {
		return false
	}
	detail := core.OrDefault(c.Detail, "本地与平台时间轴不一致，需试听确认")
	trackissue.Add(rec, "lrc_axis_doubt", "medium", detail, "replace_lyric",
		map[string]any{"reason": "axis_doubt", "cov": c.Cov, "source": c.Source, "at": float64(c.At)})
	return true
}

// manualFileSig 返回歌词文件 MD5；路径为空、不可读或超过上限时返回空串。
func manualFileSig(path string) string {
	if path == "" {
		return ""
	}
	st, err := os.Stat(path)
	if err != nil || st.IsDir() || st.Size() > manualMaxLyricReadBytes {
		return ""
	}
	b, err := os.ReadFile(path) // #nosec G304 -- 已入库曲目的歌词路径
	if err != nil {
		return ""
	}
	return core.Md5Hex(b)
}

// writeManualPlaceholder 仅在没有占位歌词时新建，不覆盖已有歌词。
func writeManualPlaceholder(rec *model.Track) string {
	if rec == nil || rec.Path == "" {
		return ""
	}
	base := strings.TrimSuffix(filepath.Base(rec.Path), filepath.Ext(rec.Path))
	target := filepath.Join(filepath.Dir(rec.Path), core.SafeFilename(base)+".lrc")
	policy := store.LoadRootPolicy()
	if !policy.CheckLoose(rec.Path).Allow || !policy.CheckLoose(target).Allow {
		return ""
	}
	unlock := store.LockPath(target)
	defer unlock()
	if _, err := os.Stat(target); err == nil {
		return target
	}
	title := core.OrDefault(rec.Title, base)
	if title == "" {
		title = base
	}
	text := fmt.Sprintf(naming.InstrumentalLrc, title, rec.Artist, rec.Album)
	if err := writePlaceholderLrc(target, text); err != nil {
		return ""
	}
	return target
}

// writePlaceholderLrc 写纯音乐占位歌词：新建文件没有留底，只做写后读回校验；
// 写入报错或内容不一致时由 TxWrite 删除半成品。
func writePlaceholderLrc(target, text string) error {
	return store.TxWrite(target, func() error {
		return store.AtomicWrite(target, text)
	}, func(p string) error {
		got, err := os.ReadFile(p) // #nosec G304 -- p 为刚写入的占位歌词
		if err != nil {
			return err
		}
		if string(got) != text {
			return fmt.Errorf("读回内容与写入不一致（写入 %d 字节，读回 %d 字节）", len(text), len(got))
		}
		return nil
	})
}
