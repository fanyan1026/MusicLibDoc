package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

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
	if !IntakeTagTarget(inside) {
		t.Fatal("音乐库内的账本目标应允许改标签")
	}
	if IntakeTagTarget(outside) {
		t.Fatal("账本中指向音乐目录外的目标不应允许改标签")
	}

	link := filepath.Join(root, "link.mp3")
	if err := os.Symlink(outside, link); err == nil {
		add(link)
		if IntakeTagTarget(link) {
			t.Fatal("指向库外的软链账本目标不应允许改标签")
		}
	}
}
