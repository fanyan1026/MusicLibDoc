package jobs

import (
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

// flushScanCoversFn 是封面落盘的测试接缝；正常路径直接消费扫描暂存并落盘。
var flushScanCoversFn = func(res *scan.ScanResult) map[string]bool {
	return res.FlushEmbeddedCovers()
}

// copyScanTracks 是提交规划阶段的第一步：只复制扫描曲目切片，不写任何文件、
// 不触碰封面暂存。后续骤降保护、取消检查、歌词路径预查全部基于复制结果完成。
func copyScanTracks(res *scan.ScanResult) []model.Track {
	if res == nil {
		return nil
	}
	return append([]model.Track(nil), res.Tracks...)
}

// flushScanCovers 是真正提交前的封面落盘步骤：调用前必须已经通过骤降保护、
// 取消/租约预检与歌词路径预查。它在写库锁外执行，避免拉长写库锁持有时间；
// 落盘失败时返回失败路径集合，调用方负责同步清理已复制的曲目切片与曲库 map。
func flushScanCovers(res *scan.ScanResult) map[string]bool {
	if res == nil {
		return nil
	}
	return flushScanCoversFn(res)
}

// dropFailedScanCovers 把落盘失败的封面引用从已构建的各份曲目切片中清掉。
func dropFailedScanCovers(failed map[string]bool, slices ...[]model.Track) {
	if len(failed) == 0 {
		return
	}
	for _, tracks := range slices {
		if len(tracks) > 0 {
			scan.DropFailedEmbeddedCovers(tracks, failed)
		}
	}
}

// dropFailedCoversFromLibrary 防御性清理已构建的新曲库 map。正常路径下
// flushScanCovers 之后已同步清理来源切片，这里只兜底调用方漏清理的场景。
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
