package scan

import (
	"github.com/fanyan1026/MusicLibDoc/internal/albumview"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// 曲目排序与单曲判定已迁至 internal/albumview；保留扫描与包内测试薄包装。

func SortAlbumTracks(ts []model.Track) []model.Track { return albumview.SortTracks(ts) }

func isSingleAlbum(first model.Track, trackCount int) bool {
	return albumview.IsSingleAlbum(first, trackCount)
}
