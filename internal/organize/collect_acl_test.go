package organize

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// Allowed 过滤必须在 limit 截断前生效：Total 与截断标记只统计当前用户可见的文件。
func TestCollectAllowedFiltersBeforeLimit(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	inbox := t.TempDir()
	root := t.TempDir()
	for _, n := range []string{"a.mp3", "b.mp3", "c.mp3"} {
		if err := os.WriteFile(filepath.Join(inbox, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := configFromMap(map[string]any{"organize": map[string]any{"inbox": inbox, "root": root}})
	cfg.Allowed = func(p string) bool { return filepath.Base(p) != "a.mp3" }

	res, err := Collect(cfg, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || filepath.Base(res.Items[0].Src) != "b.mp3" {
		t.Fatalf("过滤后应规划到 b.mp3，实际 %v", res.Items)
	}
	if res.Total != 2 || !res.Truncated() {
		t.Fatalf("可见总数应为 2 且截断，实际 total=%d truncated=%v", res.Total, res.Truncated())
	}
}

// CUE 整轨跳过数也只能统计可见文件，不能把无权目录的整轨数量带进 warnings。
func TestCollectAllowedScopesCueWarning(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	inbox := t.TempDir()
	root := t.TempDir()
	for _, n := range []string{"allowed.flac", "secret.flac", "normal.mp3"} {
		if err := os.WriteFile(filepath.Join(inbox, n), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []string{"allowed", "secret"} {
		cueText := "FILE \"" + n + ".flac\" WAVE\nTRACK 01 AUDIO\nINDEX 01 00:00:00\n"
		if err := os.WriteFile(filepath.Join(inbox, n+".cue"), []byte(cueText), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := configFromMap(map[string]any{"organize": map[string]any{"inbox": inbox, "root": root}})
	cfg.Allowed = func(p string) bool { return filepath.Base(p) != "secret.flac" }

	res, err := Collect(cfg, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || filepath.Base(res.Items[0].Src) != "normal.mp3" {
		t.Fatalf("应只保留 normal.mp3，实际 %v", res.Items)
	}
	if res.Total != 1 {
		t.Fatalf("可见总数应为 1，实际 %d", res.Total)
	}
	joined := strings.Join(res.Warnings, "|")
	if !strings.Contains(joined, "跳过 1 首") || strings.Contains(joined, "跳过 2 首") {
		t.Fatalf("CUE 跳过数应只统计可见文件，实际 warnings=%v", res.Warnings)
	}
}
