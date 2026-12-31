package scan

import (
	"os"

	"github.com/fanyan1026/MusicLibDoc/internal/coverlib"
)

// 封面查找缓存与内嵌封面状态已迁至 internal/coverlib；这里保留扫描流程包装。

func CoverCached(dir string, top bool) (string, bool) { return coverlib.CoverCached(dir, top) }

func CoverStore(dir, path string, top bool) { coverlib.CoverStore(dir, path, top) }

func CoverClear() {
	coverlib.CoverClear()
	coverlib.ClearScanCaches()
}

func CoverClearRoots(roots []string) {
	coverlib.ClearRoots(roots)
}

func prefillCoverCache(dir string, entries []os.DirEntry, dirMod int64) {
	coverlib.PrefillCache(dir, entries, dirMod)
}

func FindCover(albumDir string, top bool) string { return coverlib.FindCover(albumDir, top) }
