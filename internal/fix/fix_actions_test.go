package fix

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func allowMusicDirForTest(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()
	cfg := store.LoadConfig()
	cfg["music_dirs"] = []string{dir}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	// SaveConfig 会把「新增目录写权限探测」交给后台 worker：它会在音乐目录里
	// 建一个 .mld-write-test-* 探针文件再删掉，测试体返回时这一步未必做完。
	// 不等它收敛就结束测试，探针可能刚好落在 t.TempDir 的 RemoveAll 窗口里，
	// 清理报 "directory not empty"（CI ubuntu job 上偶发过一次）。
	t.Cleanup(func() {
		if !store.WaitDirCheckIdle(5 * time.Second) {
			t.Errorf("后台目录探测未在 5s 内收敛")
		}
	})
}

func TestActAdoptLrcMovesOrphan(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	audio := filepath.Join(dir, "周杰伦 - 晴天.flac")
	guess := filepath.Join(dir, "01 - 晴天.lrc")
	if err := os.WriteFile(audio, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(guess, []byte("[00:01.00]第一句"), 0o644); err != nil {
		t.Fatal(err)
	}
	track := map[string]any{"path": audio}
	issue := map[string]any{"extra": map[string]any{"guess_lrc": guess}}
	msg, err := testActAdoptLrc(track, issue, false)
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "周杰伦 - 晴天.lrc")
	if _, err := os.Stat(dest); err != nil {
		t.Fatalf("目标歌词未生成: %v msg=%s", err, msg)
	}
	if track["lrc_path"] != dest || track["lrc_name"] != filepath.Base(dest) {
		t.Fatalf("曲目未指向新歌词: %v", track)
	}
	if _, err := os.Stat(guess); !os.IsNotExist(err) {
		t.Fatalf("孤立歌词未被移走: %v", err)
	}
}

func TestActRenameLrcFollowsAudio(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	audio := filepath.Join(dir, "14 - 707 (伴奏).flac")
	old := filepath.Join(dir, "伴奏.lrc")
	if err := os.WriteFile(old, []byte("[00:01.00]第一句"), 0o644); err != nil {
		t.Fatal(err)
	}
	track := map[string]any{"path": audio, "lrc_path": old, "title": "晴天", "artist": "周杰伦"}
	if _, err := testActRenameLrc(track, map[string]any{}, false); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "14 - 707 (伴奏).lrc")
	if track["lrc_path"] != want {
		t.Fatalf("lrc_path=%v，应为 %s", track["lrc_path"], want)
	}
	if _, err := os.Stat(want); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("旧文件仍存在: %v", err)
	}
	// 改名只移动路径，不再生成备份。
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if strings.HasSuffix(e.Name(), ".mltx-tmp") || strings.Contains(e.Name(), ".mltx-") {
				t.Fatalf("改名不应留下临时文件: %s", e.Name())
			}
		}
	}
}

func TestActRenameAudioUsesTagTrack(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	cfg := store.LoadConfig()
	cfg["rename_audio_with_lrc"] = true
	cfg["music_dirs"] = []string{dir}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	audio := filepath.Join(dir, "旧名字.flac")
	oldLrc := filepath.Join(dir, "旧名字.lrc")
	if err := os.WriteFile(audio, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldLrc, []byte("[00:01.00]第一句"), 0o644); err != nil {
		t.Fatal(err)
	}
	track := map[string]any{
		"id":         "t1",
		"path":       audio,
		"lrc_path":   oldLrc,
		"lrc_name":   "旧名字.lrc",
		"tag_track":  "3",
		"tag_title":  "晴天",
		"tag_artist": "周杰伦",
		"title":      "文件名兜底",
		"artist":     "兜底歌手",
		"track_no":   "09",
	}
	if _, err := testActRenameAudio(track, map[string]any{}, false); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "003 - 晴天 - 周杰伦.flac")
	if track["path"] != want {
		t.Fatalf("音频未按元数据音轨号改名: %v", track["path"])
	}
	if _, err := os.Stat(want); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "003 - 晴天 - 周杰伦.lrc")); err != nil {
		t.Fatalf("同名歌词未跟随改名: %v", err)
	}
}

func TestActFixLrcMetaRewritesHead(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	lrc := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(lrc, []byte("[ti:旧名]\n[00:01.00]第一句\n[00:02.00]第二句"), 0o644); err != nil {
		t.Fatal(err)
	}
	track := map[string]any{"lrc_path": lrc, "title": "晴天", "artist": "周杰伦", "album": "七里香"}
	if _, err := testActFixLrcMeta(track, map[string]any{}, false); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(lrc)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, "[ti:晴天]") || !strings.Contains(text, "[ar:周杰伦]") || !strings.Contains(text, "[al:七里香]") {
		t.Fatalf("抬头未更新: %q", text)
	}
	if !strings.Contains(text, "[00:01.00]第一句") || strings.Contains(text, "旧名") {
		t.Fatalf("正文被破坏: %q", text)
	}
}

// CR-only（老 macOS 风格）歌词不能按 \n 切成一整行后丢正文。
func TestActFixLrcMetaHandlesCROnlyLineEndings(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	lrc := filepath.Join(dir, "song.lrc")
	old := "[ti:旧名]\r[00:01.00]第一句\r[00:02.00]第二句\r"
	if err := os.WriteFile(lrc, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	track := map[string]any{"lrc_path": lrc, "tag_title": "晴天", "tag_artist": "周杰伦", "tag_album": "七里香"}
	if _, err := testActFixLrcMeta(track, map[string]any{}, false); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(lrc)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if strings.Contains(text, "旧名") || !strings.Contains(text, "[ti:晴天]") {
		t.Fatalf("CR-only 抬头未更新：%q", text)
	}
	for _, want := range []string{"[00:01.00]第一句", "[00:02.00]第二句", "[ar:周杰伦]", "[al:七里香]"} {
		if !strings.Contains(text, want) {
			t.Fatalf("CR-only 正文被破坏，缺少 %q：%q", want, text)
		}
	}
	flat := strings.ReplaceAll(text, "\r\n", "\n")
	flat = strings.ReplaceAll(flat, "\r", "\n")
	if strings.Count(flat, "\n") < 5 {
		t.Fatalf("正文应拆成多行输出：%q", text)
	}
}

func TestActFixLrcMetaNoopWhenMatchesTags(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	lrc := filepath.Join(dir, "song.lrc")
	old := "[ti:晴天]\n[ar:周杰伦]\n[al:七里香]\n[00:01.00]第一句\n"
	if err := os.WriteFile(lrc, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	track := map[string]any{
		"lrc_path":   lrc,
		"tag_title":  "晴天",
		"tag_artist": "周杰伦",
		"tag_album":  "七里香",
	}
	msg, err := testActFixLrcMeta(track, map[string]any{}, false)
	if !errors.Is(err, ErrNoChange) {
		t.Fatalf("应返回 ErrNoChange 由调用方计入 skipped，实际 err=%v msg=%s", err, msg)
	}
	if msg != "" {
		t.Fatalf("空转不应返回成功文案，实际: %s", msg)
	}
	raw, err := os.ReadFile(lrc)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != old {
		t.Fatalf("抬头已一致时不应重写: %q", string(raw))
	}
}

func TestActFixLrcMetaPreservesHeadWhenTagEmpty(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	lrc := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(lrc, []byte("[ti:原有歌名]\n[00:01.00]第一句\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	track := map[string]any{
		"lrc_path":  lrc,
		"tag_title": "",
		"title":     "文件名兜底",
	}
	// 原抬头已存在且标签为空 → 保持原样、无需改动，返回 ErrNoChange 计入 skipped。
	msg, err := testActFixLrcMeta(track, map[string]any{}, false)
	if !errors.Is(err, ErrNoChange) {
		t.Fatalf("应返回 ErrNoChange，实际 err=%v msg=%s", err, msg)
	}
	raw, err := os.ReadFile(lrc)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, "[ti:原有歌名]") {
		t.Fatalf("标签为空时应保留原抬头: %q", text)
	}
	if strings.Contains(text, "文件名兜底") {
		t.Fatalf("不应把文件名兜底值写进抬头: %q", text)
	}
}

// 音频标签为空 + 歌词本来就没有抬头时，三个抬头都不猜：
// track["title"] 是 titleFromStem 从文件名猜的，track["album"]/["artist"]
// 无标签时是原始目录名 —— 写进 LRC 抬头等于制造错误元数据。
// 应返回 ErrNoChange 计入 skipped，歌词一个字节都不动。
func TestActFixLrcMetaNoHeadGuessWhenTagEmpty(t *testing.T) {
	dir := t.TempDir()
	allowMusicDirForTest(t, dir)
	lrc := filepath.Join(dir, "song.lrc")
	old := "[00:01.00]第一句\n[00:02.00]第二句\n"
	if err := os.WriteFile(lrc, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	track := map[string]any{
		"lrc_path":  lrc,
		"tag_title": "", "tag_artist": "", "tag_album": "",
		"title": "文件名歌名", "artist": "目录歌手", "album": "目录专辑",
	}
	msg, err := testActFixLrcMeta(track, map[string]any{}, false)
	if !errors.Is(err, ErrNoChange) {
		t.Fatalf("无标签且无抬头时应返回 ErrNoChange 计入 skipped，实际 err=%v msg=%s", err, msg)
	}
	raw, _ := os.ReadFile(lrc)
	text := string(raw)
	if text != old {
		t.Fatalf("不应往歌词写入任何猜出来的抬头: %q", text)
	}
}
