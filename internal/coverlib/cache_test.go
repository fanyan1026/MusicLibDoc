package coverlib

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeCoverFile(t *testing.T, path string, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestFindCoverPrioritySubdirAndCache(t *testing.T) {
	root := t.TempDir()
	CoverClear()
	ClearScanCaches()
	t.Cleanup(func() {
		CoverClear()
		ClearScanCaches()
	})

	// 命名封面优先级高于关键词、低优先级与任意图片。
	writeCoverFile(t, filepath.Join(root, "back.jpg"), "back")
	writeCoverFile(t, filepath.Join(root, "artwork.jpg"), "art")
	writeCoverFile(t, filepath.Join(root, "random.png"), "random")
	if got := FindCover(root, true); filepath.Base(got) != "artwork.jpg" {
		t.Fatalf("应优先选择关键词封面，实际 %q", got)
	}
	writeCoverFile(t, filepath.Join(root, "cover.jpg"), "cover")
	CoverClear()
	if got := FindCover(root, true); filepath.Base(got) != "cover.jpg" {
		t.Fatalf("命名封面应优先，实际 %q", got)
	}
	if got := FindCover(root, false); filepath.Base(got) != "cover.jpg" {
		t.Fatalf("单曲目录应返回命名封面，实际 %q", got)
	}
	if p, ok := CoverCached(root, true); !ok || filepath.Base(p) != "cover.jpg" {
		t.Fatalf("封面缓存应命中: %q %v", p, ok)
	}

	// 任意图片仅允许专辑目录兜底，单曲目录不采纳。
	arbitrary := t.TempDir()
	writeCoverFile(t, filepath.Join(arbitrary, "random.png"), "random")
	if got := FindCover(arbitrary, true); filepath.Base(got) != "random.png" {
		t.Fatalf("专辑目录应允许任意图片兜底，实际 %q", got)
	}
	if got := FindCover(arbitrary, false); got != "" {
		t.Fatalf("单曲目录不应把任意图片当封面，实际 %q", got)
	}

	// 封面在常见子目录（disc/cover.jpg）时继续下钻查找。
	sub := t.TempDir()
	if err := os.Mkdir(filepath.Join(sub, "disc"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeCoverFile(t, filepath.Join(sub, "disc", "cover.jpg"), "disc")
	if got := FindCover(sub, true); filepath.Base(got) != "cover.jpg" {
		t.Fatalf("应下钻 disc 子目录找到封面，实际 %q", got)
	}
	if got := FindCover(filepath.Join(sub, "missing"), true); got != "" {
		t.Fatalf("不存在目录应返回空: %q", got)
	}
}

func TestPrefillCacheAndFileMod(t *testing.T) {
	dir := t.TempDir()
	CoverClear()
	ClearScanCaches()
	t.Cleanup(func() {
		CoverClear()
		ClearScanCaches()
	})

	empty := t.TempDir()
	entries, err := os.ReadDir(empty)
	if err != nil {
		t.Fatal(err)
	}
	PrefillCache(empty, entries, 1)
	PrefillCache(empty, nil, 1)

	coverPath := filepath.Join(dir, "cover.jpg")
	writeCoverFile(t, coverPath, "cover")
	entries, err = os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	PrefillCache(dir, entries, 123)
	if p, ok := CoverCached(dir, true); !ok || p != coverPath {
		t.Fatalf("预热后应直接命中缓存: %q %v", p, ok)
	}
	if p, ok := CoverCached(dir, false); !ok || p != coverPath {
		t.Fatalf("单曲缓存预热也应命中: %q %v", p, ok)
	}
	if mod, ok := coverFileMod(coverPath); !ok || mod == 0 {
		t.Fatalf("封面文件 mtime 应可读: mod=%d ok=%v", mod, ok)
	}
	if _, ok := coverFileMod(filepath.Join(dir, "missing.jpg")); ok {
		t.Fatal("不存在的封面文件不应返回 mtime")
	}

	// 空封面缓存命中与过期分支。
	CoverStore(dir, "", true)
	if p, ok := CoverCached(dir, true); !ok || p != "" {
		t.Fatalf("空封面缓存短期应命中空结果: %q %v", p, ok)
	}
	CoverStore(dir, "", false)
	if _, ok := CoverCached(dir, false); ok {
		t.Fatal("单曲目录不应缓存空封面")
	}
	coverMu.Lock()
	coverCache[coverKey(dir, true)] = coverCacheEntry{path: coverPath, dirMod: coverDirMod(dir), checkedAt: time.Now().Add(-time.Hour)}
	coverMu.Unlock()
	if p, ok := CoverCached(dir, true); !ok || p != coverPath {
		t.Fatalf("命中项过期但目录 mtime 未变时应刷新并命中: %q %v", p, ok)
	}
}
