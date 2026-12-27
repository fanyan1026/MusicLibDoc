package fix_test

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/fix"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 标记纯音乐用的曲目 + 临时数据目录。
func initInstrumentalTest(t *testing.T, audioPath string) map[string]any {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()
	cfg := store.LoadConfig()
	cfg["music_dirs"] = []string{filepath.Dir(audioPath)}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	// 目录写权限探测在后台往音乐目录写探针文件，必须等它收敛后再让 t.TempDir 清理。
	t.Cleanup(func() {
		if !store.WaitDirCheckIdle(5 * time.Second) {
			t.Errorf("后台目录探测未在 5s 内收敛")
		}
	})
	return map[string]any{
		"id": "t1", "path": audioPath, "name": filepath.Base(audioPath),
		"title": "测试曲", "artist": "测试歌手", "album": "测试专辑",
		"status": "bad", "issues": []interface{}{
			map[string]any{"code": "lyric_missing", "level": "high", "fix": "download_lyric"},
		},
	}
}

// 纯音乐被错配挂了带歌词的 .lrc：人工标记纯音乐应把错配歌词替换为占位歌词。
func TestInstrumentalReplacesWrongLyric(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "song.flac")
	if err := os.WriteFile(audio, []byte("fake flac"), 0o600); err != nil {
		t.Fatal(err)
	}
	lrc := filepath.Join(dir, "song.lrc")
	wrongLyric := "[ti:错误的歌]\n[ar:别人]\n[00:10.00]这是一份错配的带歌词文件\n"
	if err := os.WriteFile(lrc, []byte(wrongLyric), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := initInstrumentalTest(t, audio)
	rec["lrc_path"] = lrc
	rec["lrc_name"] = "song.lrc"

	ok, _, msg, _ := fix.SetFlag(rec, "instrumental", true, false)
	if !ok {
		t.Fatal("标记纯音乐应成功")
	}
	if !strings.Contains(msg, "替换") {
		t.Fatalf("提示应说明已替换，得到：%s", msg)
	}
	got, err := os.ReadFile(lrc)
	if err != nil {
		t.Fatal(err)
	}
	if !fix.IsPlaceholderLrc(lrc) || strings.Contains(string(got), "这是一份错配") {
		t.Fatalf("错配歌词应被替换为占位歌词，得到：%s", got)
	}
	if core.Str(rec["lrc_path"]) != lrc {
		t.Fatalf("lrc_path 应保持指向同一路径，得到 %q", core.Str(rec["lrc_path"]))
	}
	// 不再产生备份：数据目录里不应留下任何 backups 目录或 .mltx 留底文件。
	leftovers, _ := filepath.Glob(filepath.Join(dir, ".*.mltx-*"))
	if len(leftovers) != 0 {
		t.Fatalf("写入后不应残留留底文件：%v", leftovers)
	}

}

// 曲目 lrc_path 指向改用的规范歌词时，标记纯音乐应原地替换这份歌词，
// 不能另写音频同名 .lrc 留下旧错配歌词。
func TestInstrumentalReplacesRegisteredLrcPath(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "song.flac")
	if err := os.WriteFile(audio, []byte("fake flac"), 0o600); err != nil {
		t.Fatal(err)
	}
	registered := filepath.Join(dir, "规范歌词.lrc")
	wrongLyric := "[ti:错误的歌]\n[00:10.00]这是一份错配的带歌词文件\n"
	if err := os.WriteFile(registered, []byte(wrongLyric), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := initInstrumentalTest(t, audio)
	rec["lrc_path"] = registered
	rec["lrc_name"] = "规范歌词.lrc"

	ok, _, msg, _ := fix.SetFlag(rec, "instrumental", true, false)
	if !ok {
		t.Fatalf("标记纯音乐应成功：%s", msg)
	}
	if !fix.IsPlaceholderLrc(registered) {
		t.Fatal("登记的 lrc_path 应被原地替换为占位歌词")
	}
	if _, err := os.Stat(filepath.Join(dir, "song.lrc")); !os.IsNotExist(err) {
		t.Fatalf("不应另建音频同名 .lrc：err=%v", err)
	}
	if got := core.Str(rec["lrc_path"]); !core.AbsEqual(got, registered) {
		t.Fatalf("lrc_path 应保持原登记路径，得到 %q", got)
	}
}

// 已是占位歌词时重复标记：幂等跳过，不应再次替换/改写。
func TestInstrumentalPlaceholderIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "song.flac")
	if err := os.WriteFile(audio, []byte("fake flac"), 0o600); err != nil {
		t.Fatal(err)
	}
	lrc := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(lrc, []byte("[by:乐库医生]\n[00:00.00]纯音乐，请欣赏\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := initInstrumentalTest(t, audio)
	rec["lrc_path"] = lrc
	rec["lrc_name"] = "song.lrc"

	ok, _, msg, _ := fix.SetFlag(rec, "instrumental", true, false)
	if !ok {
		t.Fatal("标记纯音乐应成功")
	}
	if strings.Contains(msg, "替换") {
		t.Fatalf("已是占位歌词不应提示替换，得到：%s", msg)
	}
}

// dryRun 预检：提示将替换，但不写盘、不改 rec 的歌词字段。
func TestInstrumentalDryRunDoesNotWrite(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "song.flac")
	if err := os.WriteFile(audio, []byte("fake flac"), 0o600); err != nil {
		t.Fatal(err)
	}
	lrc := filepath.Join(dir, "song.lrc")
	wrongLyric := "[ti:错误的歌]\n[00:10.00]错配歌词\n"
	if err := os.WriteFile(lrc, []byte(wrongLyric), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := initInstrumentalTest(t, audio)
	rec["lrc_path"] = lrc
	rec["lrc_name"] = "song.lrc"

	ok, _, msg, _ := fix.SetFlag(rec, "instrumental", true, true)
	if !ok {
		t.Fatal("预检应通过")
	}
	if !strings.Contains(msg, "预检") || !strings.Contains(msg, "替换") {
		t.Fatalf("预检应提示将替换，得到：%s", msg)
	}
	got, _ := os.ReadFile(lrc)
	if string(got) != wrongLyric {
		t.Fatalf("dryRun 不应改写歌词，得到：%s", got)
	}
}

// 扫描恢复标记 / 批量自动写占位用的 writePlaceholder：不覆盖已有歌词。
func TestWritePlaceholderKeepsExistingLyric(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "song.flac")
	if err := os.WriteFile(audio, []byte("fake flac"), 0o600); err != nil {
		t.Fatal(err)
	}
	lrc := filepath.Join(dir, "song.lrc")
	userLyric := "[ti:用户自己放的]\n[00:00.00]我的歌词\n"
	if err := os.WriteFile(lrc, []byte(userLyric), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := initInstrumentalTest(t, audio)

	p := fix.WritePlaceholder(rec)
	if p != lrc {
		t.Fatalf("应返回已有歌词路径，得到 %q", p)
	}
	got, _ := os.ReadFile(lrc)
	if string(got) != userLyric {
		t.Fatalf("writePlaceholder 不应覆盖已有歌词，得到：%s", got)
	}
}
