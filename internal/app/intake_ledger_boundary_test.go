package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// symlinkDirOrSkip 建指向目录的链接：Windows 普通用户建不了 symlink，但目录
// junction 不需要权限，Go 的 Lstat/SafeInside 解析行为与软链一致。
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

func TestIntakeTagTargetRequiresLibraryRoots(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	root := t.TempDir()
	inbox := t.TempDir()
	if err := store.UpdateConfig(func(cfg map[string]any) error {
		cfg["organize"] = map[string]any{"root": root, "inbox": inbox}
		cfg["music_dirs"] = []interface{}{root}
		return nil
	}); err != nil {
		t.Fatalf("写配置失败：%v", err)
	}

	inside := filepath.Join(root, "歌手", "专辑", "inside.mp3")
	outside := filepath.Join(t.TempDir(), "outside.mp3")
	for _, p := range []string{inside, outside} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	led, err := intake.Default()
	if err != nil {
		t.Fatalf("打开账本失败：%v", err)
	}
	add := func(dst string) {
		t.Helper()
		if _, err := led.Add(intake.Entry{
			Source: intake.SourceManual,
			Src:    filepath.Join(inbox, filepath.Base(dst)),
			Dst:    dst,
			Status: intake.StatusPlaced,
		}); err != nil {
			t.Fatalf("写账本失败：%v", err)
		}
	}
	add(inside)
	add(outside)
	if !New().Intake.TagTarget(inside) {
		t.Fatal("音乐库内的账本目标应允许改标签")
	}
	if New().Intake.TagTarget(outside) {
		t.Fatal("账本中指向音乐目录外的目标不应允许改标签")
	}

	link := filepath.Join(root, "link.mp3")
	if err := os.Symlink(outside, link); err == nil {
		add(link)
		if New().Intake.TagTarget(link) {
			t.Fatal("指向库外的软链账本目标不应允许改标签")
		}
	}

	// 受支持的库内软链专辑布局：专辑目录软链到另一卷，逻辑路径仍在音乐库根内，
	// 改标签应放行；上面直接指向库外的文件软链仍应拒绝。
	outsideAlbum := filepath.Join(t.TempDir(), "另一卷", "专辑")
	if err := os.MkdirAll(outsideAlbum, 0o755); err != nil {
		t.Fatal(err)
	}
	realInAlbum := filepath.Join(outsideAlbum, "song.mp3")
	if err := os.WriteFile(realInAlbum, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	albumLink := filepath.Join(root, "歌手", "软链专辑")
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
	logical := filepath.Join(albumLink, "song.mp3")
	add(logical)
	if !New().Intake.TagTarget(logical) {
		t.Fatal("库内软链专辑里的账本目标应允许改标签")
	}
}
