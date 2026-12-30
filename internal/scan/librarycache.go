package scan

// 曲库视图缓存的装配层：状态与锁在 internal/store，数据拼装由本包完成。
// 曲目与专辑元数据默认直接读曲库仓储；视图构建保留同包测试钩子以隔离数据库。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// loadTracksForView 取曲目列表。视图构建只读曲目，直接使用类型化切片；
// 有只读共享入口时优先用它，避免十万首曲目每次构建都整表深拷贝。
func loadTracksForView() []model.Track {
	if trackList == nil {
		return nil
	}
	return trackList()
}

// albumMetaView 把专辑元数据投影成视图输出载荷。这里是视图/JSON 边界，
// 曲目与扫描主链本身全部使用 model.Track / model.Album。
func albumMetaView(tbl map[string]model.Album) map[string]any {
	if tbl == nil {
		return nil
	}
	out := make(map[string]any, len(tbl))
	for id, a := range tbl {
		out[id] = codec.Obj(a)
	}
	return out
}

func currentAlbumMetaView() map[string]any {
	if loadAlbumMeta == nil {
		return nil
	}
	return albumMetaView(loadAlbumMeta())
}

func init() {
	store.LibraryBuilder = func() store.LibraryPayload {
		tracks := loadTracksForView()
		orphans := []string{}
		store.DbRead(func(lib *model.Library) {
			if lib.Orphans != nil {
				orphans = append([]string{}, lib.Orphans...)
			}
		})
		return store.LibraryPayload(buildLibrary(tracks, orphans, currentAlbumMetaView()))
	}
	store.SkeletonLibraryBuilder = func(compact bool) store.LibraryPayload {
		// 单测/启动早期可能将曲目读取钩子置空以隔离数据库：
		// 返回 nil 让调用方回退完整视图裁剪，不要在这里 panic。
		if trackList == nil {
			return nil
		}
		if loadAlbumMeta == nil {
			return nil
		}
		tracks := loadTracksForView()
		if tracks == nil {
			return nil
		}
		orphans := []string{}
		store.DbRead(func(lib *model.Library) {
			if lib.Orphans != nil {
				orphans = append([]string{}, lib.Orphans...)
			}
		})
		return store.LibraryPayload(buildSkeletonLibrary(tracks, orphans, currentAlbumMetaView(), compact))
	}
}
