package albummeta

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestTagScrapeRejectsPathOutsideMusicDirs(t *testing.T) {
	setupTempDataDir(t)
	musicRoot := t.TempDir()
	cfg := store.LoadConfig()
	cfg["music_dirs"] = []string{musicRoot}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !store.WaitDirCheckIdle(5 * time.Second) {
			t.Errorf("后台目录探测未在 5s 内收敛")
		}
	})
	if err := tagScrapePathError(""); err == nil {
		t.Fatal("空路径应被拒绝")
	}
	if err := tagScrapePathError(filepath.Join(musicRoot, "a.flac")); err != nil {
		t.Fatalf("音乐目录内路径应允许：%v", err)
	}
	outside := filepath.Join(t.TempDir(), "evil.flac")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := tagScrapePathError(outside); err == nil {
		t.Fatal("音乐目录外路径应被拒绝")
	}
	s := &tagScrape{}
	if s.write(model.Track{Name: "evil", Path: outside}, map[string]string{"title": "x"}, nil) {
		t.Fatal("根外路径不应执行写标签")
	}
	raw, err := os.ReadFile(outside)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "secret" {
		t.Fatalf("根外文件不应被修改：%q", raw)
	}
}
