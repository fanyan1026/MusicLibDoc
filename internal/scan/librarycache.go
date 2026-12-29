package scan

// 曲库视图缓存的装配层：状态与锁在 internal/store，数据拼装由本包完成。
// 曲库读取实现仍在 main，通过类型化的 TrackList / LoadAlbumMeta 注入。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

var LibraryCache = store.LibraryCache()

// loadTracksRaw 取曲目列表并转成视图构建器内部的 raw 记录。
// TrackListReadOnly 存在时用浅共享编码（Obj(true)），与旧视图构建路径一致。
func loadTracksRaw() []map[string]any {
	var tracks []model.Track
	readOnly := false
	if TrackListReadOnly != nil {
		tracks = TrackListReadOnly()
		readOnly = true
	} else if TrackList != nil {
		tracks = TrackList()
	}
	if tracks == nil {
		return nil
	}
	out := make([]map[string]any, len(tracks))
	for i, t := range tracks {
		out[i] = t.Obj(readOnly)
	}
	return out
}

func albumMetaRaw() map[string]any {
	if LoadAlbumMeta == nil {
		return nil
	}
	tbl := LoadAlbumMeta()
	out := make(map[string]any, len(tbl))
	for id, a := range tbl {
		out[id] = a.Obj()
	}
	return out
}

func init() {
	store.LibraryBuilder = func() store.LibraryPayload {
		tracks := loadTracksRaw()
		orphans := []string{}
		store.DbRead(func(lib *model.Library) {
			if lib.Orphans != nil {
				orphans = append([]string{}, lib.Orphans...)
			}
		})
		return store.LibraryPayload(buildLibrary(tracks, orphans, albumMetaRaw()))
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
		tracks := loadTracksRaw()
		if tracks == nil {
			return nil
		}
		orphans := []string{}
		store.DbRead(func(lib *model.Library) {
			if lib.Orphans != nil {
				orphans = append([]string{}, lib.Orphans...)
			}
		})
		return store.LibraryPayload(buildSkeletonLibrary(tracks, orphans, albumMetaRaw(), compact))
	}
}
