package scan

import (
	"sort"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// SortAlbumTracks 按碟号、曲号、文件名稳定排序，且不改动原切片。
func SortAlbumTracks(ts []model.Track) []model.Track {
	tr := append([]model.Track{}, ts...)
	sort.SliceStable(tr, func(i, j int) bool {
		di, dj := core.NumOr(tr[i].Disc, 0), core.NumOr(tr[j].Disc, 0)
		if di != dj {
			return di < dj
		}
		ti, tj := tr[i].TrackNo, tr[j].TrackNo
		if ti != tj {
			// 曲号字符串在 1000 以上是 4 位、999 以下是 3 位，直接按字典序会把
			// "1000" 排在 "999" 前；能解析成整数时按数值比较。
			ni, erri := strconv.Atoi(strings.TrimSpace(ti))
			nj, errj := strconv.Atoi(strings.TrimSpace(tj))
			if erri == nil && errj == nil && ni != nj {
				return ni < nj
			}
			return ti < tj
		}
		return tr[i].Name < tr[j].Name
	})
	return tr
}
