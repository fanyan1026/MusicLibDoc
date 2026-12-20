package jobs

import (
	"reflect"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// mergeWatchScanTracks 在写锁内按当前曲库合并本次扫描到的曲目，不改动 tracks。
// 只返回真正需要落库的条目：和锁内当前值完全一致的曲目（绝大多数是签名未变、
// 原样复用的）不写，避免监听扫描一次事件就把整根曲目 upsert 一遍。
// 扫描内部字段 reused 必须先摘掉再比较/落库，与全库扫描 changeScanTracks 同口径。
func mergeWatchScanTracks(tracks, prevTracks core.Obj, next map[string]core.Obj) map[string]core.Obj {
	merged := make(map[string]core.Obj, len(next))
	for id, rec := range next {
		base, _ := prevTracks[id].(core.Obj)
		cur, _ := tracks[id].(core.Obj)
		// 扫描使用的是开始时的快照；提交时必须以锁内最新值合并，避免覆盖
		// 扫描期间完成的人工标记、歌词下载或核对结果。
		out := withoutScanMark(MergeTrackSave(base, rec, cur))
		if cur != nil && reflect.DeepEqual(cur, out) {
			continue
		}
		merged[id] = out
	}
	return merged
}
