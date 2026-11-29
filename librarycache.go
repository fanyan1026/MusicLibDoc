package main

// 曲库视图缓存的装配层包装：状态与锁在 internal/store，
// 数据拼装逻辑仍由 main 提供，通过 LibraryBuilder 注入。

import "github.com/fanyan1026/MusicLibDoc/internal/store"

type libraryCacheT = store.LibraryCacheT

var libraryCache = store.LibraryCache()

func init() {
	store.LibraryBuilder = func() Obj {
		tracks := trackList()
		orphans := []string{}
		dbRead(func(db Obj) {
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
		return buildLibrary(tracks, orphans, loadAlbumMeta())
	}
}
