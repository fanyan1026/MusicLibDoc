package jobs

import (
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

// dropFailedCoversFromSlices 把封面落盘失败清空同步到任务层已复制的曲目切片。
func dropFailedCoversFromSlices(failedPaths map[string]bool, slices ...[]model.Track) {
	if len(failedPaths) == 0 {
		return
	}
	for _, tracks := range slices {
		scan.DropFailedEmbeddedCovers(tracks, failedPaths)
	}
}

// dropFailedCoversFromLibrary 同步清理已构建的新曲库 map（buildDB/全自动在
// FlushEmbeddedCovers 之前就把 tracks 复制进了 map）。
func dropFailedCoversFromLibrary(db *model.Library, failedPaths map[string]bool) {
	if db == nil || len(failedPaths) == 0 {
		return
	}
	for id, tr := range db.Tracks {
		if p := tr.CoverEmbeddedPath; p != "" && failedPaths[p] {
			tr.ClearCoverRef()
			db.Tracks[id] = tr
		}
	}
}
