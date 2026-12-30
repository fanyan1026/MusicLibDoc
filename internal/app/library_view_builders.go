package app

// 曲库视图缓存的数据装配：曲目与专辑元数据从仓储读取，纯投影由视图构建器完成。
// 生产装配在进程组合根显式安装，不依赖包 init 改全局。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// InstallLibraryViewBuilders 把曲库视图构建器安装到 store 缓存。
func InstallLibraryViewBuilders() {
	store.LibraryBuilder = buildLibraryFromStore
	store.SkeletonLibraryBuilder = buildSkeletonFromStore
}

func viewTracksFromStore() []model.Track {
	var out []model.Track
	library.Tracks.Each(func(t model.Track) { out = append(out, t) })
	return out
}

func viewAlbumMetaFromStore() map[string]any {
	tbl := store.LoadAlbumMeta()
	if tbl == nil {
		return nil
	}
	out := make(map[string]any, len(tbl))
	for id, a := range tbl {
		out[id] = codec.Obj(a)
	}
	return out
}

func viewOrphansFromStore() []string {
	orphans := []string{}
	store.DbRead(func(lib *model.Library) {
		if lib.Orphans != nil {
			orphans = append([]string{}, lib.Orphans...)
		}
	})
	return orphans
}

func buildLibraryFromStore() store.LibraryPayload {
	tracks := viewTracksFromStore()
	return store.LibraryPayload(buildLibrary(tracks, viewOrphansFromStore(), viewAlbumMetaFromStore()))
}

func buildSkeletonFromStore(compact bool) store.LibraryPayload {
	tracks := viewTracksFromStore()
	return store.LibraryPayload(buildSkeletonLibrary(tracks, viewOrphansFromStore(), viewAlbumMetaFromStore(), compact))
}

