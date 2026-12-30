package coverlib

// 封面内容寻址哈希反推与缓存容量配置。

import (
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// CoverHashOfPath 从内容寻址路径（<hash>.jpg / <hash>_w500.jpg）反推哈希；
// 旧版 embedded-<64hex>.jpg 命名返回空串。
func CoverHashOfPath(p string) string {
	if p == "" {
		return ""
	}
	stem := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
	// 缩略图 <hash>_w500.jpg 的 stem 不是合法哈希，先按 media 的命名规则去掉后缀。
	stem = strings.TrimSuffix(stem, media.CoverThumbSuffix)
	if media.IsCoverHash(stem) {
		return stem
	}
	return ""
}

// CacheLimitBytes 读配置 cover_cache_max_mb，默认 2 GiB。
func CacheLimitBytes() int64 {
	mb := store.LoadConfigSnapshot().CoverCacheMaxMB
	if mb <= 0 {
		mb = int(media.DefaultCoverCacheBytes >> 20)
	}
	return int64(mb) << 20
}

// EmbeddedCoverPathIn 算出内嵌封面按「目录 + 内容哈希」复用的缓存落盘路径。
func EmbeddedCoverPathIn(dir string, data []byte) string {
	return media.CoverStorePath(media.CoverHashReuse(dir, data))
}
