package store

// 曲目与专辑行的 typed 读写边界：SQLite 仍以 Obj 行存储，但 store 对业务层提供
// model.Library / model.Track，调用方不再自己持有整库 map。

import (
	"fmt"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// DbTracksChange 在写锁内提供 typed 曲目快照与显式变更集。
// 回调只能通过 ch 登记改动；不要修改传入的 lib/tracks。
func DbTracksChange(fn func(lib *model.Library, tracks []model.Track, ch *Change)) error {
	return DbChange(func(lib *model.Library, ch *Change) {
		fn(lib, lib.TrackList(), ch)
	})
}

// ReplaceDBWithTrackModels 用 typed 曲目列表替换/合并曲库；changedIDs 为 nil
// 时按 reused 标记推断哪些行需要写。next 是扫描拼出的新库（tracks 之外的
// 字段由调用方填好），merge 负责 albums/meta 等非曲目字段的变更登记。
func ReplaceDBWithTrackModels(next *model.Library, tracks []model.Track, changedIDs map[string]bool,
	merge func(cur, next *model.Library, ch *Change)) error {
	return replaceDBWithTrackModels(next, tracks, changedIDs, nil, merge, false, false)
}

// ReplaceDBWithTrackModelsForFullScan 允许在损坏保护下用完整扫描恢复曲库；
// scanComplete 必须由扫描侧确认本次没有坏根、被中断或读取失败的目录。
func ReplaceDBWithTrackModelsForFullScan(scanComplete bool, next *model.Library, tracks []model.Track, changedIDs map[string]bool,
	merge func(cur, next *model.Library, ch *Change)) error {
	return replaceDBWithTrackModels(next, tracks, changedIDs, nil, merge, true, scanComplete)
}

// ReplaceDBWithTrackModelsMerging 在写库锁内把扫描结果与实时曲库合并：
// mergeTracks 以写锁内的 cur 和初始扫描结果 next 计算最终 tracks，避免扫描
// 启动快照覆盖扫描期间通过接口写入的人工标记、核对结论或改名记录。
func ReplaceDBWithTrackModelsMerging(next *model.Library, tracks []model.Track, changedIDs map[string]bool,
	mergeTracks func(cur, next *model.Library) []model.Track,
	merge func(cur, next *model.Library, ch *Change)) error {
	return replaceDBWithTrackModels(next, tracks, changedIDs, mergeTracks, merge, false, false)
}

// ReplaceDBWithTrackModelsMergingForFullScan 是带损坏恢复的锁内合并版本；
// 只有 scanComplete 为 true 的完整扫描才能解除损坏保护并整库恢复。
func ReplaceDBWithTrackModelsMergingForFullScan(scanComplete bool, next *model.Library, tracks []model.Track, changedIDs map[string]bool,
	mergeTracks func(cur, next *model.Library) []model.Track,
	merge func(cur, next *model.Library, ch *Change)) error {
	return replaceDBWithTrackModels(next, tracks, changedIDs, mergeTracks, merge, true, scanComplete)
}

func trackModelTable(tracks []model.Track) map[string]model.Track {
	tbl := make(map[string]model.Track, len(tracks))
	for _, t := range tracks {
		tbl[t.ID] = t
	}
	return tbl
}

func replaceDBWithTrackModels(next *model.Library, tracks []model.Track, changedIDs map[string]bool,
	mergeTracks func(cur, next *model.Library) []model.Track,
	merge func(cur, next *model.Library, ch *Change), allowCorruptRecovery, scanComplete bool) error {
	if next == nil {
		return fmt.Errorf("新曲库为空，拒绝替换")
	}
	next.Tracks = trackModelTable(tracks)
	return replaceDBWithMergeChange(next, func(cur, next *model.Library, ch *Change) {
		if mergeTracks != nil {
			next.Tracks = trackModelTable(mergeTracks(cur, next))
		}
		changeTrackModels(cur, next, changedIDs, ch)
		if merge != nil {
			merge(cur, next, ch)
		}
	}, allowCorruptRecovery, scanComplete)
}

func changeTrackModels(cur, next *model.Library, changedIDs map[string]bool, ch *Change) {
	for id, t := range next.Tracks {
		if _, existed := cur.Tracks[id]; existed {
			if changedIDs != nil && !changedIDs[id] {
				continue
			}
			if changedIDs == nil {
				if reused, _ := t.Extra["reused"].(bool); reused {
					continue
				}
			}
		}
		o := t.ObjExact()
		delete(o, "reused")
		ch.SetTrack(id, model.TrackFromObj(o))
	}
	for id := range cur.Tracks {
		if _, still := next.Tracks[id]; !still {
			ch.DelTrack(id)
		}
	}
}
