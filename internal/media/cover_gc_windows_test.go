//go:build windows

package media

import (
	"os"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 缩略图被占用时必须保留原图：先删缩略图、失败即停，避免出现
// 「原图没了、缩略图还在」的半删状态（下一次 GC 会继续尝试）。
func TestCoverStoreGCKeepsOrigWhenThumbLocked(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	hash := "abcdef0123456789"
	if err := os.MkdirAll(CoverStoreDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(CoverStorePath(hash), []byte("orig"), 0o600); err != nil {
		t.Fatal(err)
	}
	thumb := CoverStoreThumbPath(hash)
	if err := os.WriteFile(thumb, []byte("thumb"), 0o600); err != nil {
		t.Fatal(err)
	}
	// force 保留「刚写入 2 分钟」保护，这里把文件改成旧的才能走到删除分支。
	old := time.Now().Add(-time.Hour)
	for _, p := range []string{CoverStorePath(hash), thumb} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	locked, err := os.Open(thumb)
	if err != nil {
		t.Fatal(err)
	}
	defer locked.Close()

	if _, removed, failed, _ := CoverStoreGC(map[string]bool{}, map[string]bool{}, 0); removed != 0 || failed == 0 {
		t.Fatalf("缩略图被占用时应清理失败，实际 removed=%d failed=%d", removed, failed)
	}
	if _, err := os.Stat(CoverStorePath(hash)); err != nil {
		t.Fatalf("缩略图删不掉时必须保留原图：%v", err)
	}

	// 释放句柄后下一次 GC 应能自愈，把缩略图和原图一起清掉。
	locked.Close()
	if _, removed, _, _ := CoverStoreGC(map[string]bool{}, map[string]bool{}, 0); removed != 1 {
		t.Fatalf("句柄释放后应清掉该哈希，实际 removed=%d", removed)
	}
	if _, err := os.Stat(CoverStorePath(hash)); !os.IsNotExist(err) {
		t.Fatalf("原图应已删除：%v", err)
	}
}
