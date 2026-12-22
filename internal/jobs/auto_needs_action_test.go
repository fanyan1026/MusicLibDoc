package jobs

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func issue(code, level, fix string, manual bool) map[string]any {
	o := map[string]any{"code": code, "level": level, "fix": fix}
	if manual {
		o["manual"] = true
	}
	return o
}

// 纯提醒（info / manual / 无修复动作）没有自动修复手段，永远清不掉。
// 若把它们算作待处理，带这些提醒的曲目会被每轮扫描/实时监控反复塞进
// 自动刮削，任务完成又发 webhook，表现为「一直提示 N 首自动刮削」。
func TestAutoNeedsActionIgnoresPureInfoIssues(t *testing.T) {
	cases := []struct {
		name   string
		issues []interface{}
	}{
		{"内嵌提醒 info", []interface{}{issue("inline_only", "info", "export_inline_lyrics", true)}},
		{"内嵌不一致 info", []interface{}{issue("inline_mismatch", "info", "write_inline_lyrics", true)}},
		{"标签与文件夹不符 info", []interface{}{issue("tag_mismatch", "info", "", false)}},
		{"manual 低危提醒", []interface{}{issue("something", "low", "fix_lrc_meta", true)}},
		{"无修复动作", []interface{}{issue("whatever", "low", "", false)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tr := map[string]any{
				"status":   "ok",
				"lrc_path": "/vol1/music/a.lrc",
				"issues":   c.issues,
			}
			if AutoNeedsAction(model.TrackFromObj(tr)) {
				t.Fatalf("纯提醒不应触发自动刮削，实际触发：%v", c.issues)
			}
		})
	}
}

func TestAutoNeedsActionIgnoresDuplicateLyricWarning(t *testing.T) {
	// 离线判重发现的「两首歌共用同一份歌词」需要人工判断，自动刮削没有
	// 可靠依据替用户选哪一份。若把它算待处理，会反复重下歌词、刷新 mtime，
	// 导致 fsnotify 扫描 → 又判重 → 又刮削的死循环。
	tr := map[string]any{
		"status":   "warn",
		"lrc_path": "/vol1/music/a.lrc",
		"issues": []interface{}{
			map[string]any{
				"code": "lrc_wrong", "level": "medium", "fix": "replace_lyric",
				"extra": map[string]any{"reason": "duplicate"},
			},
		},
	}
	if AutoNeedsAction(model.TrackFromObj(tr)) {
		t.Fatal("重复歌词警告不应触发自动刮削循环")
	}
}

func TestAutoNeedsActionStillTriggersForFixableIssues(t *testing.T) {
	tr := map[string]any{
		"status":   "warn",
		"lrc_path": "/vol1/music/a.lrc",
		"issues": []interface{}{
			issue("tag_mismatch", "low", "fix_lrc_meta", false),
		},
	}
	if !AutoNeedsAction(model.TrackFromObj(tr)) {
		t.Fatal("有可修复的 low issue 应触发自动刮削")
	}
}

func TestAutoNeedsActionInlineOnlyStillWantsLrc(t *testing.T) {
	// 有内嵌歌词但没有 .lrc：即使只有 info 级 inline_only，也应自动补一份 .lrc。
	tr := map[string]any{
		"status":     "ok",
		"lrc_path":   "",
		"inline_key": "inline:xxx",
		"issues": []interface{}{
			issue("inline_only", "info", "export_inline_lyrics", true),
		},
	}
	if !AutoNeedsAction(model.TrackFromObj(tr)) {
		t.Fatal("有内嵌歌词但无 .lrc 应触发自动补歌词")
	}
}
