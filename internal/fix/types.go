package fix

import (
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

// Manual 是曲目人工标记的固定字段集合（纯音乐 / 非双语 / 已处理）。
// 歌词指纹与时间戳随标记一起保存，歌词文件变化后由 ApplyManual 判定失效。
type Manual struct {
	Instrumental    bool
	InstrumentalAt  int64
	NotBilingual    bool
	NotBilingualSig string
	NotBilingualAt  int64
	Perfect         bool
	PerfectSig      string
	PerfectAt       int64
}

func (m *Manual) empty() bool {
	return !m.Instrumental && !m.NotBilingual && !m.Perfect
}

func manualFromMap(src map[string]any) *Manual {
	if src == nil {
		return nil
	}
	m := &Manual{}
	m.Instrumental, _ = src["instrumental"].(bool)
	m.InstrumentalAt = int64(core.NumOr(src["instrumental_at"], 0))
	m.NotBilingual, _ = src["notbilingual"].(bool)
	m.NotBilingualSig = core.Str(src["notbilingual_sig"])
	m.NotBilingualAt = int64(core.NumOr(src["notbilingual_at"], 0))
	m.Perfect, _ = src["perfect"].(bool)
	m.PerfectSig = core.Str(src["perfect_sig"])
	m.PerfectAt = int64(core.NumOr(src["perfect_at"], 0))
	return m
}

func (m *Manual) toMap() map[string]any {
	out := map[string]any{}
	if m == nil {
		return out
	}
	if m.Instrumental {
		out["instrumental"] = true
		if m.InstrumentalAt != 0 {
			out["instrumental_at"] = m.InstrumentalAt
		}
	}
	if m.NotBilingual {
		out["notbilingual"] = true
		if m.NotBilingualSig != "" {
			out["notbilingual_sig"] = m.NotBilingualSig
		}
		if m.NotBilingualAt != 0 {
			out["notbilingual_at"] = m.NotBilingualAt
		}
	}
	if m.Perfect {
		out["perfect"] = true
		if m.PerfectSig != "" {
			out["perfect_sig"] = m.PerfectSig
		}
		if m.PerfectAt != 0 {
			out["perfect_at"] = m.PerfectAt
		}
	}
	return out
}

func (m *Manual) writeTo(t *model.Track) {
	if t == nil {
		return
	}
	raw := m.toMap()
	t.SetExtra("manual", raw)
	t.Manual = len(raw) > 0
}

func (m *Manual) clearInstrumental() {
	m.Instrumental = false
	m.InstrumentalAt = 0
}

func (m *Manual) clearNotBilingual() {
	m.NotBilingual = false
	m.NotBilingualSig = ""
	m.NotBilingualAt = 0
}

func (m *Manual) clearPerfect() {
	m.Perfect = false
	m.PerfectSig = ""
	m.PerfectAt = 0
}

func stampEdited(track *model.Track) {
	if track != nil {
		track.SetExtra("edited_at", time.Now().Unix())
	}
}

func stampFlagsAt(track *model.Track) {
	if track != nil {
		track.SetExtra("flags_at", time.Now().Unix())
	}
}

func extraValue(track *model.Track, key string) (any, bool) {
	if track == nil || track.Extra == nil {
		return nil, false
	}
	v, ok := track.Extra[key]
	return v, ok
}

func extraMap(track *model.Track, key string) map[string]any {
	v, _ := extraValue(track, key)
	m, _ := v.(map[string]any)
	return m
}

// issueExtraMap 读取旧 issues 结构里嵌套的 extra 字段（如 target_lrc/overwrite）。
func issueExtraMap(issue model.Issue) map[string]any {
	if issue.Extra == nil {
		return nil
	}
	m, _ := issue.Extra["extra"].(map[string]any)
	return m
}

func issueExtraValue(issue model.Issue, key string) (any, bool) {
	if m := issueExtraMap(issue); m != nil {
		if v, ok := m[key]; ok {
			return v, true
		}
	}
	if issue.Extra != nil {
		if v, ok := issue.Extra[key]; ok {
			return v, true
		}
	}
	return nil, false
}

func issueExtraString(issue model.Issue, key, fallback string) string {
	if v, ok := issueExtraValue(issue, key); ok {
		if s := core.Str(v); s != "" {
			return s
		}
	}
	return fallback
}

func issueOverwrite(issue model.Issue) bool {
	// 兼容两种写法：issue 顶层 overwrite，以及 scan issue 的 extra.overwrite；
	// 任一为 true 即视为已确认（与旧逻辑的 OR 语义一致）。
	if issue.Extra != nil {
		if b, _ := issue.Extra["overwrite"].(bool); b {
			return true
		}
	}
	if m := issueExtraMap(issue); m != nil {
		if b, _ := m["overwrite"].(bool); b {
			return true
		}
	}
	return false
}

// applyScan 是 scan 迁移完成前的窄适配：fix 自己维护 model.Track，
// 只把 issues/status 的既有计算委托给 scan 的 raw map helper，再转换回来。
// 迁移 scan 的 issue/status helper 后应直接删除此函数。
func applyScan(track *model.Track, fn func(raw map[string]any)) {
	if track == nil || fn == nil {
		return
	}
	raw := track.Obj()
	fn(raw)
	*track = model.TrackFromObj(raw)
}

func dropIssue(track *model.Track, code string) {
	if track == nil {
		return
	}
	applyScan(track, func(raw map[string]any) { scan.DropIssue(raw, code) })
}

func dropLyricIssues(track *model.Track, keepInstrumental bool) {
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
	applyScan(track, func(raw map[string]any) { scan.RecomputeStatus(raw) })
}

func setIssuesEmpty(track *model.Track) {
	if track == nil {
		return
	}
	track.Issues = []model.Issue{}
	applyScan(track, func(raw map[string]any) { scan.RecomputeStatus(raw) })
}

func addIssue(track *model.Track, code, level, detail, fix string, extra map[string]any) {
	if track == nil {
		return
	}
	applyScan(track, func(raw map[string]any) {
		scan.AddIssue(raw, code, level, detail, fix, extra)
	})
}

// RenamePlan 是重命名动作的目标规划结果。
type RenamePlanResult struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind,omitempty"`
	Action    string `json:"action"`
	OldPath   string `json:"old_path,omitempty"`
	NewPath   string `json:"new_path,omitempty"`
	OldLrc    string `json:"old_lrc,omitempty"`
	NewLrc    string `json:"new_lrc,omitempty"`
	MoveLrc   bool   `json:"move_lrc,omitempty"`
	AdoptLrc  bool   `json:"adopt_lrc,omitempty"`
	AdoptPath string `json:"adopt_path,omitempty"`
	Status    string `json:"status"`
	Reason    string `json:"reason,omitempty"`
}
