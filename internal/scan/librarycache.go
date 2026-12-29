package scan

// 曲库视图缓存的装配层：状态与锁在 internal/store，数据拼装由本包完成。
// 曲库读取实现仍在 main，通过 TrackList / LoadAlbumMeta 注入。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

var LibraryCache = store.LibraryCache()

func init() {
	loadTracks := func() []map[string]any {
		if TrackListReadOnly != nil {
			return TrackListReadOnly()
		}
		return TrackList()
	}
	store.LibraryBuilder = func() store.LibraryPayload {
		tracks := loadTracks()
		orphans := []string{}
		store.DbRead(func(lib *model.Library) {
			if lib.Orphans != nil {
				orphans = append([]string{}, lib.Orphans...)
			}
		})
		return store.LibraryPayload(buildLibrary(tracks, orphans, LoadAlbumMeta()))
	}
	store.SkeletonLibraryBuilder = func(compact bool) store.LibraryPayload {
		// 单测/启动早期可能只注入了 LibraryBuilder 或尚未注入曲库读取回调：
		// 返回 nil 让调用方回退完整视图裁剪，不要在这里 panic。
		if TrackList == nil && TrackListReadOnly == nil {
			return nil
		}
		if LoadAlbumMeta == nil {
			return nil
		}
		tracks := loadTracks()
		if tracks == nil {
			return nil
		}
		orphans := []string{}
		store.DbRead(func(lib *model.Library) {
			if lib.Orphans != nil {
				orphans = append([]string{}, lib.Orphans...)
			}
		})
		return store.LibraryPayload(buildSkeletonLibrary(tracks, orphans, LoadAlbumMeta(), compact))
	}
}
