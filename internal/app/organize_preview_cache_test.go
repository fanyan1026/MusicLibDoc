package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestOrganizePreviewCacheHitExpireAndInvalidate(t *testing.T) {
	store.InitPathsForTest()
	base := t.TempDir()
	inbox := filepath.Join(base, "inbox")
	root := filepath.Join(base, "library")
	for _, dir := range []string{inbox, root} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cfg := organize.ConfigFromSnapshot(store.ConfigFromObj(map[string]any{
		"organize": map[string]any{"inbox": inbox, "root": root},
	}))
	svc := New()
	svc.Organize.InvalidateOrganizePreview()
	t.Cleanup(svc.Organize.InvalidateOrganizePreview)

	collect := func() int {
		res, err := svc.Organize.CollectOrganizePreview(cfg, "cache-key")
		if err != nil {
			t.Fatalf("收集待整理预览失败：%v", err)
		}
		return res.Total
	}
	if got := collect(); got != 0 {
		t.Fatalf("初始空目录 total 应为 0，实际 %d", got)
	}
	if err := os.WriteFile(filepath.Join(inbox, "fresh.mp3"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := collect(); got != 0 {
		t.Fatalf("TTL 内应命中缓存保持 0，实际 %d", got)
	}
	svc.Organize.organizePreview.mu.Lock()
	svc.Organize.organizePreview.at = time.Now().Add(-time.Hour)
	svc.Organize.organizePreview.mu.Unlock()
	if got := collect(); got != 1 {
		t.Fatalf("缓存过期后应看到新文件 total=1，实际 %d", got)
	}
	svc.Organize.InvalidateOrganizePreview()
	if err := os.WriteFile(filepath.Join(inbox, "second.mp3"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := collect(); got != 2 {
		t.Fatalf("显式失效后应重新收集 total=2，实际 %d", got)
	}
}
