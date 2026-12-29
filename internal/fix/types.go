package fix

import (
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

// Manual 是 model.Manual 的别名，保留 fix 包既有导出 API。
type Manual = model.Manual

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

func dropIssue(track *model.Track, code string) {
	if track == nil {
		return
	}
	scan.DropIssue(track, code)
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
	scan.RecomputeStatus(track)
}

func setIssuesEmpty(track *model.Track) {
	if track == nil {
		return
	}
	track.Issues = []model.Issue{}
	scan.RecomputeStatus(track)
}

func addIssue(track *model.Track, code, level, detail, fix string, extra map[string]any) {
	if track == nil {
		return
	}
	scan.AddIssue(track, code, level, detail, fix, model.NoteParams(extra))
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
