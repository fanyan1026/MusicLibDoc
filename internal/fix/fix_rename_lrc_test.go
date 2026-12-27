package fix_test

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func allowMusicDir(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	oldDirs := store.LoadConfig()["music_dirs"]
	cfg := store.LoadConfig()
	cfg["music_dirs"] = []string{dir}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !store.WaitDirCheckIdle(5 * time.Second) {
			t.Errorf("后台目录探测未在 5s 内收敛")
		}
		cfg := store.LoadConfig()
		cfg["music_dirs"] = oldDirs
		_ = store.SaveConfig(cfg)
	})
}

// 目标 .lrc 已存在时不能再报“目标文件已存在”，应直接改用该文件且不丢数据。
func TestActRenameLrcAdoptsExistingTarget(t *testing.T) {
	dir := t.TempDir()
	allowMusicDir(t, dir)
	cur := writeTestLRC(t, dir, "伴奏.lrc")
	target := writeTestLRC(t, dir, "14 - 707 (伴奏).lrc")
	track := map[string]any{
		"path":     filepath.Join(dir, "14 - 707 (伴奏).flac"),
		"lrc_path": cur,
		"lrc_name": filepath.Base(cur),
		"title":    "707 (伴奏)",
		"artist":   "一支榴莲",
	}
	issue := map[string]any{"extra": map[string]any{"expected_name": "14 - 707 (伴奏).lrc"}}
	msg, err := fix.ActRenameLrc(track, issue, false)
	if err != nil {
		t.Fatalf("目标已存在时应改用而不是报错：%v", err)
	}
	if got := core.Str(track["lrc_path"]); got != target {
		t.Fatalf("曲目应指向已存在的规范歌词，得到 %q，期望 %q", got, target)
	}
	if _, err := os.Stat(cur); err != nil {
		t.Fatalf("原歌词不应被删除：%v", err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("规范歌词不应被改动：%v", err)
	}
	if msg == "" {
		t.Fatal("应返回可展示的处理说明")
	}
}

func TestActRenameLrcAdoptDryRunDoesNotMutate(t *testing.T) {
	dir := t.TempDir()
	allowMusicDir(t, dir)
	cur := writeTestLRC(t, dir, "伴奏.lrc")
	target := writeTestLRC(t, dir, "14 - 707 (伴奏).lrc")
	track := map[string]any{"path": filepath.Join(dir, "14 - 707 (伴奏).flac"), "lrc_path": cur, "lrc_name": "伴奏.lrc"}
	issue := map[string]any{"extra": map[string]any{"expected_name": "14 - 707 (伴奏).lrc"}}
	if _, err := fix.ActRenameLrc(track, issue, true); err != nil {
		t.Fatalf("预检不应报错：%v", err)
	}
	if got := core.Str(track["lrc_path"]); got != cur {
		t.Fatalf("预检不应修改曲目路径，得到 %q", got)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("预检不应改动目标歌词：%v", err)
	}
}

// 同目录已有规范命名歌词时，扫描给出“改用同名歌词”动作，避免用户点了才撞名失败。
func TestInspectTrackSuggestsAdoptWhenNamedLrcExists(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "一支榴莲", "荒芜之境")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	audio := filepath.Join(dir, "14 - 707 (伴奏).flac")
	if err := os.WriteFile(audio, []byte("not a real flac"), 0o644); err != nil {
		t.Fatal(err)
	}
	cur := writeTestLRC(t, dir, "伴奏.lrc")
	writeTestLRC(t, dir, "14 - 707 (伴奏).lrc")
	rec := scan.InspectTrackWithHint(audio, cur, map[string]any{}, nil)
	found := false
	for _, i := range scan.IssueList(rec) {
		if core.Str(i["code"]) == "filename_mismatch" {
			found = true
			if core.Str(i["fix"]) != "adopt_named_lrc" {
				t.Fatalf("应给出 adopt_named_lrc，得到 %q（detail=%s）", core.Str(i["fix"]), core.Str(i["detail"]))
			}
			if core.Str(scan.GetExtra(i)["target_lrc"]) == "" {
				t.Fatal("应带上已存在的规范歌词路径")
			}
		}
	}
	if !found {
		t.Fatal("期望出现 filename_mismatch 提醒")
	}
}

func TestInspectTrackIgnoresStemCase(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "Song.flac")
	if err := os.WriteFile(audio, []byte("not a real flac"), 0o644); err != nil {
		t.Fatal(err)
	}
	lrc := writeTestLRC(t, dir, "song.lrc")
	rec := scan.InspectTrackWithHint(audio, lrc, map[string]any{}, nil)
	for _, i := range scan.IssueList(rec) {
		if core.Str(i["code"]) == "filename_mismatch" {
			t.Fatalf("只差大小写不应报文件名不一致：%s", core.Str(i["detail"]))
		}
	}
}

// 标题含 #数字（如 Imagine Dragons 的 #1）时，scan.AudioNameKey 不应返回空字符串。
// 否则 trackNoHeadRe 把 #1 当音轨号头删掉，scan.SameAudioName 永远不匹配，误报文件名不符。
func TestAudioNameKeyHashNumberTitle(t *testing.T) {
	cases := []struct{ name, want string }{
		{"#1", "1"},
		{"06 #1", "1"},
		{"#2", "2"},
		{"707", "707"},      // 纯数字歌名（一支榴莲的 707）
		{"04 - 707", "707"}, // 音轨号 + 纯数字歌名
		{"Imagine Dragons - #1", "imaginedragons1"},
		{"Track 01", "track01"},            // 独立占位符保留（可能是真正的歌名）
		{"01", "01"},                       // 独立数字保留
		{"#1 Some Song", "somesong"},       // #1 是前缀时正常删
		{"Track 01 Some Song", "somesong"}, // Track 01 是前缀时正常删
	}
	for _, c := range cases {
		got := scan.AudioNameKey(c.name)
		if got != c.want {
			t.Errorf("scan.AudioNameKey(%q) = %q, want %q", c.name, got, c.want)
		}
	}
	// 同音频名匹配：06 #1.flac 和 06 #1.lrc 应该匹配
	if !scan.SameAudioName("06 #1", "#1") {
		t.Error("scan.SameAudioName(\"06 #1\", \"#1\") 应该匹配")
	}
	if !scan.SameAudioName("06 #1", "06 #1") {
		t.Error("scan.SameAudioName(\"06 #1\", \"06 #1\") 应该匹配")
	}
}

// 全面边界测试：各种特殊文件名不应误报"文件名不符"。
// 每个 case 模拟「音频文件名 stem」和「歌词文件名 stem」，它们应该匹配。
func TestSameAudioNameEdgeCases(t *testing.T) {
	cases := []struct {
		name   string
		audio  string // 音频文件名（不含扩展名）
		lrc    string // 歌词文件名（不含扩展名）
		should bool   // 是否应该匹配
	}{
		// 纯数字标题
		{"707 同名", "04 - 707", "04 - 707", true},
		{"707 歌词不带音轨号", "04 - 707", "707", true},
		{"707 歌词带歌手", "04 - 707", "一支榴莲 - 707", true},
		{"01 同名", "01", "01", true},
		{"100 同名", "100", "100", true},

		// #数字标题
		{"#1 同名", "06 #1", "06 #1", true},
		{"#1 歌词不带音轨号", "06 #1", "#1", true},
		{"#1 歌词带歌手", "06 #1", "Imagine Dragons - #1", true},

		// 带括号
		{"带伴奏括号", "14 - 707 (伴奏)", "14 - 707 (伴奏)", true},
		{"带伴奏括号-歌词不带音轨号", "14 - 707 (伴奏)", "707 (伴奏)", true},
		{"带伴奏括号-歌词带歌手", "14 - 707 (伴奏)", "一支榴莲 - 707 (伴奏)", true},
		{"带Live括号", "05 - Shape of You (Live)", "Shape of You (Live)", true},

		// 中文标题
		{"中文同名", "04. 曙光", "04. 曙光", true},
		{"中文歌词不带音轨号", "04. 曙光", "曙光", true},
		{"中文歌词带歌手", "04. 曙光", "林俊杰 - 曙光", true},

		// 英文标题
		{"英文同名", "03 - Shape of You", "03 - Shape of You", true},
		{"英文歌词不带音轨号", "03 - Shape of You", "Shape of You", true},
		{"英文歌词带歌手", "03 - Shape of You", "Ed Sheeran - Shape of You", true},

		// 特殊字符
		{"带冒号", "06 - Song: Title", "Song: Title", true},
		{"带斜杠", "07 - Song/Title", "Song/Title", true},

		// 极短标题
		{"单字符", "08 - A", "A", true},
		{"连字符", "09 - -", "-", true},

		// 不应匹配的情况
		{"完全不同的名字", "04 - 707", "Some Other Song", false},
		{"空字符串", "", "Something", false},
	}
	for _, c := range cases {
		got := scan.SameAudioName(c.audio, c.lrc)
		if got != c.should {
			t.Errorf("%s: scan.SameAudioName(%q, %q) = %v, want %v", c.name, c.audio, c.lrc, got, c.should)
		}
	}
}

// writeTestLRC 写一份最小 LRC，返回绝对路径。
func writeTestLRC(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("[00:01.00]hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// 改用同名歌词前必须确认目标是音乐目录内的普通文件：目录或软链不能登记成
// lrc_path；规划与执行两侧都要拦。
func TestAdoptRejectsNonRegularTarget(t *testing.T) {
	dir := t.TempDir()
	allowMusicDir(t, dir)
	cur := writeTestLRC(t, dir, "旧名.lrc")
	dest := filepath.Join(dir, "Song.lrc")
	if err := os.Mkdir(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	track := map[string]any{"id": "t1", "path": filepath.Join(dir, "Song.flac"), "lrc_path": cur}
	if _, err := fix.PlanRenameAction(track, "rename_lrc", map[string]any{}); err == nil || !strings.Contains(err.Error(), "不是普通文件") {
		t.Fatalf("rename_lrc 规划应拒绝目录目标，实际 %v", err)
	}
	if _, err := fix.PlanRenameAction(track, "adopt_named_lrc",
		map[string]any{"extra": map[string]any{"target_lrc": dest}}); err == nil || !strings.Contains(err.Error(), "不是普通文件") {
		t.Fatalf("adopt_named_lrc 规划应拒绝目录目标，实际 %v", err)
	}
	if _, err := fix.ActAdoptNamedLrc(track,
		map[string]any{"extra": map[string]any{"target_lrc": dest}}, false); err == nil || !strings.Contains(err.Error(), "不是普通文件") {
		t.Fatalf("执行侧应拒绝目录目标，实际 %v", err)
	}
	// 软链（指向另一个普通文件）同样不是普通文件。
	if err := os.Remove(dest); err != nil {
		t.Fatal(err)
	}
	real := writeTestLRC(t, dir, "real.lrc")
	if err := os.Symlink(real, dest); err != nil {
		t.Skipf("当前环境无法创建软链：%v", err)
	}
	if _, err := fix.PlanRenameAction(track, "rename_lrc", map[string]any{}); err == nil {
		t.Fatal("rename_lrc 规划应拒绝软链目标")
	}
	if _, err := fix.ActAdoptNamedLrc(track,
		map[string]any{"extra": map[string]any{"target_lrc": dest}}, false); err == nil {
		t.Fatal("执行侧应拒绝软链目标")
	}
}

// 目标 .lrc 已被曲库里另一首曲目登记时不能「改用」：否则两首歌共用一份歌词，
// 给任一首修歌词都会把另一首的歌词整份覆盖。
func TestAdoptRejectsLrcOwnedByAnotherTrack(t *testing.T) {
	dir := t.TempDir()
	allowMusicDir(t, dir)
	cur := writeTestLRC(t, dir, "旧名.lrc")
	dest := writeTestLRC(t, dir, "Song.lrc")
	if err := store.DbChange(func(lib *model.Library, ch *store.Change) {
		ch.SetTrack("other", model.Track{ID: "other", LrcPath: dest})
	}); err != nil {
		t.Fatal(err)
	}
	track := map[string]any{"id": "t1", "path": filepath.Join(dir, "Song.flac"), "lrc_path": cur}
	issue := map[string]any{"extra": map[string]any{"target_lrc": dest}}
	if _, err := fix.PlanRenameAction(track, "rename_lrc", map[string]any{}); err == nil || !strings.Contains(err.Error(), "已被其他曲目使用") {
		t.Fatalf("rename_lrc 规划应拒绝已被占用的目标，实际 %v", err)
	}
	if _, err := fix.PlanRenameAction(track, "adopt_named_lrc", issue); err == nil || !strings.Contains(err.Error(), "已被其他曲目使用") {
		t.Fatalf("adopt_named_lrc 规划应拒绝已被占用的目标，实际 %v", err)
	}
	if _, err := fix.ActAdoptNamedLrc(track, issue, false); err == nil || !strings.Contains(err.Error(), "已被其他曲目使用") {
		t.Fatalf("执行侧应拒绝已被占用的目标，实际 %v", err)
	}
	// 目标就是本曲目自己的歌词时不算被占用。
	track["id"] = "other"
	if _, err := fix.PlanRenameAction(track, "rename_lrc", map[string]any{}); err != nil {
		t.Fatalf("目标就是本曲目自己的歌词时不应拒绝：%v", err)
	}
}
