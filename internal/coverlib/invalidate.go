package coverlib

// 扫描缓存按根目录失效：局部/监控扫描只清本次扫描根下的封面查找、mtime 与
// 内嵌封面负缓存，保留其它目录的缓存，避免一次小范围扫描把首屏预热结果清空。

import (
	"path/filepath"
	"strings"
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func cacheKeyPath(key string) string {
	if i := strings.IndexByte(key, 0); i >= 0 {
		return key[:i]
	}
	return key
}

func pathUnderRoots(path string, roots []string) bool {
	if path == "" {
		return false
	}
	for _, root := range roots {
		if root == "" {
			continue
		}
		r := filepath.Clean(root)
		if core.SamePath(path, r) || core.PathHasPrefix(path, r) {
			return true
		}
	}
	return false
}

func clearSyncMapUnderRoots(m *sync.Map, roots []string) {
	m.Range(func(k, _ interface{}) bool {
		key, _ := k.(string)
		if pathUnderRoots(cacheKeyPath(key), roots) {
			m.Delete(k)
		}
		return true
	})
}

// ClearRoots 按扫描根范围清理封面缓存与内嵌封面负缓存；roots 为空时退化为全量清理。
func ClearRoots(roots []string) {
	if len(roots) == 0 {
		CoverClear()
		ClearScanCaches()
		return
	}
	coverMu.Lock()
	for key := range coverCache {
		if pathUnderRoots(cacheKeyPath(key), roots) {
			delete(coverCache, key)
		}
	}
	for key := range coverFileMods {
		if pathUnderRoots(key, roots) {
			delete(coverFileMods, key)
		}
	}
	coverMu.Unlock()
	clearSyncMapUnderRoots(&coverExists, roots)
	clearSyncMapUnderRoots(&embeddedCoverMemo, roots)
	clearSyncMapUnderRoots(&coverNoEmbedded, roots)
	clearSyncMapUnderRoots(&coverReadFailed, roots)
}
