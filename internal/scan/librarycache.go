package scan

// 曲库视图缓存的装配层：状态与锁在 internal/store，数据拼装由本包完成。
// 曲库读取实现仍在 main，通过 TrackList / LoadAlbumMeta 注入。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

var LibraryCache = store.LibraryCache()

func init() {
	store.LibraryBuilder = func() store.LibraryPayload {
		tracks := TrackList()
		orphans := []string{}
		store.DbRead(func(lib *model.Library) {
			if lib.Orphans != nil {
				orphans = append([]string{}, lib.Orphans...)
			}
		})
		return store.LibraryPayload(buildLibrary(tracks, orphans, LoadAlbumMeta()))
	}
}
