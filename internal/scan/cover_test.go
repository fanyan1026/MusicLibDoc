package scan_test

import (
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeCoverTestFile(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("not-a-real-image-but-enough-for-path-selection"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFindCoverPrefersNamedOverArbitrary(t *testing.T) {
	dir := t.TempDir()
	scan.CoverClear()
	writeCoverTestFile(t, filepath.Join(dir, "01.png"))
	writeCoverTestFile(t, filepath.Join(dir, "Folder.JPG"))

	got := scan.FindCover(dir, true)
	want := filepath.Join(dir, "Folder.JPG")
	if got != want {
		t.Fatalf("常见封面名应优先，got %q want %q", got, want)
	}
}

func TestFindCoverUsesAnyImageInAlbumDir(t *testing.T) {
	dir := t.TempDir()
	scan.CoverClear()
	writeCoverTestFile(t, filepath.Join(dir, "专辑图 01.jpg"))

	got := scan.FindCover(dir, true)
	if got == "" {
		t.Fatal("多曲专辑目录应可用任意图片兜底")
	}
	if base := filepath.Base(got); base != "专辑图 01.jpg" {
		t.Fatalf("选错图片: %q", base)
	}
}

func TestFindCoverSingleDirOnlyNamed(t *testing.T) {
	dir := t.TempDir()
	scan.CoverClear()
	writeCoverTestFile(t, filepath.Join(dir, "artist.png"))

	if got := scan.FindCover(dir, false); got != "" {
		t.Fatalf("单曲目录不应把任意图片当封面，got %q", got)
	}
	writeCoverTestFile(t, filepath.Join(dir, "cover.png"))
	if got := scan.FindCover(dir, false); filepath.Base(got) != "cover.png" {
		t.Fatalf("单曲目录仍应识别显式封面名，got %q", got)
	}
}

func TestFindCoverLowPriorityImageIsLastResort(t *testing.T) {
	dir := t.TempDir()
	scan.CoverClear()
	writeCoverTestFile(t, filepath.Join(dir, "back.jpg"))
	writeCoverTestFile(t, filepath.Join(dir, "photo.png"))

	got := scan.FindCover(dir, true)
	if filepath.Base(got) != "photo.png" {
		t.Fatalf("封底图只在没有更合适图片时兜底，got %q", got)
	}
}

func TestFindCoverCacheSeesNewImage(t *testing.T) {
	dir := t.TempDir()
	scan.CoverClear()
	if got := scan.FindCover(dir, true); got != "" {
		t.Fatalf("空目录不应有封面，got %q", got)
	}
	time.Sleep(20 * time.Millisecond)
	writeCoverTestFile(t, filepath.Join(dir, "cover.jpg"))

	got := scan.FindCover(dir, true)
	if filepath.Base(got) != "cover.jpg" {
		t.Fatalf("目录新增图片后缓存应失效，got %q", got)
	}
}
