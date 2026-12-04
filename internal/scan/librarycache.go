package scan

// 曲库视图缓存的装配层：状态与锁在 internal/store，数据拼装由本包完成。
// 曲库读取实现仍在 main，通过 TrackList / LoadAlbumMeta 注入。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

var LibraryCache = store.LibraryCache()

func init() {
	store.LibraryBuilder = func() core.Obj {
		tracks := TrackList()
		orphans := []string{}
		store.DbRead(func(db core.Obj) {
			if v, ok := db["orphans"].([]interface{}); ok {
				for _, x := range v {
					if s, ok := x.(string); ok {
						orphans = append(orphans, s)
					}
				}
			} else if v, ok := db["orphans"].([]string); ok {
				orphans = v
			}
		})
		return buildLibrary(tracks, orphans, LoadAlbumMeta())
	}
}
