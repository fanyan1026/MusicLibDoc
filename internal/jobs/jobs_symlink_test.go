package jobs

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// symlinkDirOrSkip 在 Windows 用无需权限的目录 junction，其它平台用软链。
func symlinkDirOrSkip(t *testing.T, target, link string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
			t.Skipf("本机不能建目录 junction：%v\n%s", err, out)
		}
	} else if err := os.Symlink(target, link); err != nil {
		t.Skipf("本机不能建目录软链：%v", err)
	}
	t.Cleanup(func() { _ = os.Remove(link) })
}

// 实时监控事件来自库内软链专辑时，不能被严格路径校验过滤掉；库外真实路径
// 仍应过滤，避免未授权目录进入增量扫描。
func TestNormalizeWatchRootsKeepsSymlinkAlbum(t *testing.T) {
	initJobsTestData(t)
	root := t.TempDir()
	outsideAlbum := filepath.Join(t.TempDir(), "另一卷", "专辑")
	if err := os.MkdirAll(outsideAlbum, 0o755); err != nil {
		t.Fatal(err)
	}
	albumLink := filepath.Join(root, "歌手", "软链专辑")
	if err := os.MkdirAll(filepath.Dir(albumLink), 0o755); err != nil {
		t.Fatal(err)
	}
	symlinkDirOrSkip(t, outsideAlbum, albumLink)
	store.SetAllowedSymlinkTargetsForTest([]string{outsideAlbum})
	t.Cleanup(func() { store.SetAllowedSymlinkTargetsForTest(nil) })
	cfg := map[string]any{
		"music_dirs":           []interface{}{root},
		"allowed_symlink_dirs": []interface{}{outsideAlbum},
	}

	got := normalizeWatchRoots(cfg, []string{albumLink})
	if len(got) != 1 || got[0] != filepath.Clean(albumLink) {
		t.Fatalf("库内软链专辑变化目录应保留逻辑路径：%v", got)
	}
	if got := normalizeWatchRoots(cfg, []string{outsideAlbum}); len(got) != 0 {
		t.Fatalf("库外真实路径变化目录应过滤：%v", got)
	}
}

// 库内软链专辑里的歌词终处理应按逻辑路径放行；库外歌词仍拒绝写入。
func TestFinalizeLocalLyricAllowsSymlinkAlbum(t *testing.T) {
	dir := libraryWithMusicDir(t)
	outsideAlbum := filepath.Join(t.TempDir(), "另一卷", "专辑")
	if err := os.MkdirAll(outsideAlbum, 0o755); err != nil {
		t.Fatal(err)
	}
	albumLink := filepath.Join(dir, "歌手", "软链专辑")
	if err := os.MkdirAll(filepath.Dir(albumLink), 0o755); err != nil {
		t.Fatal(err)
	}
	symlinkDirOrSkip(t, outsideAlbum, albumLink)
	if err := store.UpdateConfig(func(cfg map[string]any) error {
		cfg["allowed_symlink_dirs"] = []interface{}{outsideAlbum}
		return nil
	}); err != nil {
		t.Fatalf("授权软链目标目录失败：%v", err)
	}

	audio := filepath.Join(albumLink, "a.flac")
	lrc := filepath.Join(albumLink, "a.lrc")
	if err := os.WriteFile(audio, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lrc, []byte("[00:01.00]你好\n[00:03.00]世界\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	opt := core.LyricWriteOptions{Zh: "off", Bi: "std", FillMeta: true}
	track := model.Track{ID: "t1", Path: audio, LrcPath: lrc, Title: "测试曲"}
	changed, err := finalizeLocalLyric(track, opt, false)
	if err != nil || !changed {
		t.Fatalf("库内软链专辑歌词应允许写盘：changed=%v err=%v", changed, err)
	}
	if raw, err := os.ReadFile(lrc); err != nil || !strings.Contains(string(raw), "测试曲") {
		t.Fatalf("歌词未写入软链专辑：%q err=%v", string(raw), err)
	}

	outsideDir := t.TempDir()
	outsideLrc := filepath.Join(outsideDir, "x.lrc")
	if err := os.WriteFile(outsideLrc, []byte("[00:01.00]越界\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := finalizeLocalLyric(model.Track{Path: audio, LrcPath: outsideLrc}, opt, false); err == nil {
		t.Fatal("库外歌词必须拒绝写入")
	}
}
