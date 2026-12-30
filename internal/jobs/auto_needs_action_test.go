package jobs

import (
	"encoding/json"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

// auto_sig 基线必须跨内存 int64 与 SQLite 读回 float64 保持稳定匹配；
// 升级前已存的旧格式文本也要认，不能让整库重新入队。
func TestAutoSigMatchesNumberKindsAndLegacyText(t *testing.T) {
	sigMem := []interface{}{
		[]interface{}{int64(14), int64(1798344434123456789)},
		[]interface{}{[]interface{}{int64(14), int64(1798344434123456791), "md5"}},
		"r", "std",
	}
	raw, err := json.Marshal(sigMem)
	if err != nil {
		t.Fatal(err)
	}
	var sigDB interface{}
	if err := json.Unmarshal(raw, &sigDB); err != nil {
		t.Fatal(err)
	}
	key := normalizeAutoSig(sigMem)
	if key == "" || key != normalizeAutoSig(sigDB) {
		t.Fatalf("int64/float64 的自动刮削签名键不一致：%q vs %q", key, normalizeAutoSig(sigDB))
	}
	legacyFromDB := core.Str(sigDB)
	legacyFromMem := core.Str(sigMem)
	for _, cur := range []interface{}{sigMem, sigDB} {
		for _, stored := range []string{key, legacyFromDB, legacyFromMem} {
			if !autoSigMatches(stored, cur) {
				t.Fatalf("基线 %q 应同时匹配内存 int64 与数据库 float64 签名", stored)
			}
		}
	}
	if autoSigMatches("", sigMem) || autoSigMatches("other", sigMem) {
		t.Fatal("空基线或不同签名不能误判为已处理")
	}

	track := codec.TrackFromObj(map[string]any{"id": "t1", "sig": sigDB, "auto_sig": key, "path": "/m/a.flac"})
	if cand, seen := autoScrapePickModels([]model.Track{track}, 10); len(cand) != 0 || len(seen) != 0 {
		t.Fatalf("数据库 float64 签名命中 canonical 基线时不应重新入队：cand=%v seen=%v", cand, seen)
	}
	legacyTrack := codec.TrackFromObj(map[string]any{"id": "t2", "sig": sigDB, "auto_sig": legacyFromDB, "path": "/m/b.flac"})
	if cand, seen := autoScrapePickModels([]model.Track{legacyTrack}, 10); len(cand) != 0 || len(seen) != 0 {
		t.Fatalf("旧格式基线也应认得当前签名：cand=%v seen=%v", cand, seen)
	}
}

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
			if AutoNeedsAction(codec.TrackFromObj(tr)) {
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
	if AutoNeedsAction(codec.TrackFromObj(tr)) {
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
	if !AutoNeedsAction(codec.TrackFromObj(tr)) {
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
	if !AutoNeedsAction(codec.TrackFromObj(tr)) {
		t.Fatal("有内嵌歌词但无 .lrc 应触发自动补歌词")
	}
}

// 自动刮削固定用默认歌词选项（bi=std、zh=off），双语整理/简繁转换不会执行。
// 这类问题算待处理会让曲目每次签名变化都被选中却修不动，写封面后实时监控
// 还会再选一轮，形成空转和重复通知。
func TestAutoNeedsActionIgnoresLyricFormatActions(t *testing.T) {
	cases := []struct {
		name string
		code string
		fix  string
	}{
		{"疑似双语弱提醒", "bilingual_suspect", "merge_bilingual"},
		{"双语未统一", "bilingual_unmerged", "merge_bilingual"},
		{"歌词重复", "lyric_duplicated", "merge_bilingual"},
		{"繁体字提醒", "traditional_text", "to_simplified"},
		{"繁体转简体动作", "traditional_text", "to_traditional"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tr := map[string]any{
				"status":   "warn",
				"lrc_path": "/vol1/music/a.lrc",
				"issues":   []interface{}{issue(c.code, "low", c.fix, false)},
			}
			if AutoNeedsAction(codec.TrackFromObj(tr)) {
				t.Fatalf("%s(%s) 不会被自动刮削执行，不应触发", c.code, c.fix)
			}
		})
	}
	// 同时带可执行的本地修复时仍应入队。
	tr := map[string]any{
		"status":   "warn",
		"lrc_path": "/vol1/music/a.lrc",
		"issues": []interface{}{
			issue("bilingual_suspect", "low", "merge_bilingual", false),
			issue("lrc_meta_missing", "low", "fix_lrc_meta", false),
		},
	}
	if !AutoNeedsAction(codec.TrackFromObj(tr)) {
		t.Fatal("仍有可执行修复时应触发自动刮削")
	}
}

func TestLyricFormatOnlyNotAutoCandidate(t *testing.T) {
	track := codec.TrackFromObj(map[string]any{
		"id": "a", "path": "/lib/a.flac", "lrc_path": "/lib/a.lrc",
		"sig": "s-new", "auto_sig": "s-old", "status": "warn",
		"issues": []interface{}{issue("bilingual_suspect", "low", "merge_bilingual", false)},
	})
	cands, seen := autoScrapePickModels([]model.Track{track}, 10)
	if len(cands) != 0 {
		t.Fatalf("只有歌词格式提醒不应进入自动候选，实际：%v", cands)
	}
	if len(seen) != 1 || seen[0] != "a" {
		t.Fatalf("应只更新基线签名，实际：%v", seen)
	}
	if ids := collectWatchAutoIDs([]model.Track{track}); len(ids) != 0 {
		t.Fatalf("实时监控也不应因只有歌词格式提醒入队，实际：%v", ids)
	}
}
