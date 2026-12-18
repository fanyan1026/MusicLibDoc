package jobs

import "github.com/fanyan1026/MusicLibDoc/internal/core"

// mergeWatchScanTracks 在写锁内按当前曲库合并本次扫描到的曲目，不改动 tracks。
func mergeWatchScanTracks(tracks, prevTracks core.Obj, next map[string]core.Obj) map[string]core.Obj {
	merged := make(map[string]core.Obj, len(next))
	for id, rec := range next {
		base, _ := prevTracks[id].(core.Obj)
		cur, _ := tracks[id].(core.Obj)
		// 扫描使用的是开始时的快照；提交时必须以锁内最新值合并，避免覆盖
		// 扫描期间完成的人工标记、歌词下载或核对结果。
		merged[id] = MergeTrackSave(base, rec, cur)
	}
	return merged
}

func ApplyWatchScanTracks(tracks, prevTracks core.Obj, next map[string]core.Obj, removeIDs []string) {
	for id, rec := range mergeWatchScanTracks(tracks, prevTracks, next) {
		tracks[id] = rec
	}
	for _, id := range removeIDs {
		delete(tracks, id)
	}
}
