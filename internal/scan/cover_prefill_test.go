package scan

import (
	"os"
	"path/filepath"
	"testing"
)

// 扫描遍历读过的目录项应直接预热封面路径；FindCover 随后命中缓存，
// 即使目录 mtime 不再变化也不再需要重新枚举目录。
func TestPrefillCoverCacheFromWalker(t *testing.T) {
	root := t.TempDir()
	album := filepath.Join(root, "Artist", "Album")
	if err := os.MkdirAll(album, 0o755); err != nil {
		t.Fatal(err)
	}
	cover := filepath.Join(album, "cover.jpg")
	if err := os.WriteFile(cover, []byte("cover-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(album, "01.flac"), []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	CoverClear()
	t.Cleanup(CoverClear)

	if _, _, err := iterFiles(root, true, nil, nil); err != nil {
		t.Fatalf("iterFiles: %v", err)
	}
	top, okTop := CoverCached(album, true)
	single, okSingle := CoverCached(album, false)
	if !okTop || top != cover || !okSingle || single != cover {
		t.Fatalf("walker 未预热封面命中：top=%q/%v single=%q/%v", top, okTop, single, okSingle)
	}
	if got := FindCover(album, true); got != cover {
		t.Fatalf("FindCover 应命中预热结果，got %q", got)
	}
}

// 目录里只有任意图片（非显式封面名）时，top=true 应预热，top=false 不预热，
// 与 FindCover 在专辑目录与单曲目录的语义保持一致。
func TestPrefillCoverCacheSingleVsTop(t *testing.T) {
	dir := t.TempDir()
	img := filepath.Join(dir, "artist.png")
	if err := os.WriteFile(img, []byte("image"), 0o644); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	CoverClear()
	t.Cleanup(CoverClear)
	prefillCoverCache(dir, entries, 1)
	if _, ok := CoverCached(dir, true); !ok {
		t.Fatal("top=true 应预热任意图片兜底")
	}
	if _, ok := CoverCached(dir, false); ok {
		t.Fatal("top=false 不应缓存任意图片")
	}
}
