// Package albumview 提供专辑展示层的纯数据规则：曲目排序与单曲专辑判定。
// 不依赖扫描、存储或媒体包，供扫描流程与 app 曲库视图共用。
package albumview

import (
	"sort"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/naming"
)

// SortTracks 按碟号、曲号、文件名稳定排序，且不改动原切片。
func SortTracks(ts []model.Track) []model.Track {
	tr := append([]model.Track{}, ts...)
	sort.SliceStable(tr, func(i, j int) bool {
		di, dj := naming.DiscNo(tr[i].Disc), naming.DiscNo(tr[j].Disc)
		if di != dj {
			return di < dj
		}
		ti, tj := tr[i].TrackNo, tr[j].TrackNo
		if ti != tj {
			// 曲号字符串在 1000 以上是 4 位、999 以下是 3 位，直接按字典序会把
			// "1000" 排在 "999" 前；能解析成整数时按数值比较。
			ni, oki := naming.ParseTrackNo(ti)
			nj, okj := naming.ParseTrackNo(tj)
			if oki && okj && ni != nj {
				return ni < nj
			}
			return ti < tj
		}
		return tr[i].Name < tr[j].Name
	})
	return tr
}

// IsSingleAlbum 与扫描保留同一套单曲判定：除了原始 is_single 标记，
// 只有一首曲目且没有 album_artist_tag 时也按单曲处理。
func IsSingleAlbum(first model.Track, trackCount int) bool {
	if first.IsSingle {
		return true
	}
	return trackCount == 1 && strings.TrimSpace(first.AlbumArtistTag) == ""
}
