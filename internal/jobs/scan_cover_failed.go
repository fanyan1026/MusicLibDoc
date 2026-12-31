package jobs

import (
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

// flushScanCovers 是封面落盘的测试接缝；正常路径直接消费扫描暂存并落盘。
var flushScanCovers = func(res *scan.ScanResult) map[string]bool {
	return res.FlushEmbeddedCovers()
}

// prepareScanCommit 是手动扫描、自动扫描与实时增量扫描提交前的唯一入口：
// 在取消/坏根/空扫描/骤降等保护通过之后、构建任何曲库 map/任务快照/合并切片
// 之前，先落盘内嵌封面并清理失败引用，再复制出一份已清理的扫描结果。
// 调用方只从返回的切片继续构建，不再各自维护“先复制、后 flush、再同步清理”
// 的时序；dropFailedCoversFromLibrary 只作为防御存在。
func prepareScanCommit(res *scan.ScanResult) ([]model.Track, map[string]bool) {
	if res == nil {
		return nil, nil
	}
	failed := flushScanCovers(res)
	tracks := append([]model.Track(nil), res.Tracks...)
	if len(failed) > 0 {
		scan.DropFailedEmbeddedCovers(tracks, failed)
	}
	return tracks, failed
}

// dropFailedCoversFromLibrary 防御性清理已构建的新曲库 map。正常路径下
// prepareScanCommit 已经清理过来源切片，这里只兜底调用方漏清理的场景。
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
