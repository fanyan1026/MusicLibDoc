package repo

// 曲目与专辑行的 typed 读写边界：SQLite 仍以 Obj 行存储，但 store 对业务层提供
// model.Library / model.Track，调用方不再自己持有整库 map。

import (
	"fmt"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// DbTracksChange 在写锁内提供 typed 曲目快照与显式变更集。
// 回调只能通过 ch 登记改动；不要修改传入的 lib/tracks。
func DbTracksChange(fn func(lib *model.Library, tracks []model.Track, ch *Change)) error {
	return DbTracksChangeErr(func(lib *model.Library, tracks []model.Track, ch *Change) error {
		fn(lib, tracks, ch)
		return nil
	})
}

// DbTracksChangeErr 与 DbTracksChange 相同，但回调返回错误时放弃提交：
// 用于在写锁内复核租约/取消状态，失效时不落盘也不改内存曲库。
func DbTracksChangeErr(fn func(lib *model.Library, tracks []model.Track, ch *Change) error) error {
	return dbChangeErr(func(lib *model.Library, ch *Change) error {
		return fn(lib, lib.TrackList(), ch)
	})
}

// ReplaceDBWithTrackModels 用 typed 曲目列表替换/合并曲库；changedIDs 为 nil
// 时按 reused 标记推断哪些行需要写。next 是扫描拼出的新库（tracks 之外的
// 字段由调用方填好），merge 负责 albums/meta 等非曲目字段的变更登记。
func ReplaceDBWithTrackModels(next *model.Library, tracks []model.Track, changedIDs map[string]bool,
	merge func(cur, next *model.Library, ch *Change)) error {
	return replaceDBWithTrackModels(next, tracks, changedIDs, nil,
		func(cur, next *model.Library, ch *Change) error {
			if merge != nil {
				merge(cur, next, ch)
			}
			return nil
		}, false, false, false)
}

// ReplaceDBWithTrackModelsForFullScan 允许在损坏保护下用完整扫描恢复曲库；
// scanComplete 必须由扫描侧确认本次没有坏根、被中断或读取失败的目录。
// forceRecovery 只在用户看过坏路径清单并二次确认后传入，用来越过读取失败/
// 跳过目录保护；空曲库保护仍由 store 拒绝。
func ReplaceDBWithTrackModelsForFullScan(scanComplete bool, next *model.Library, tracks []model.Track, changedIDs map[string]bool,
	merge func(cur, next *model.Library, ch *Change), forceRecovery ...bool) error {
	return replaceDBWithTrackModels(next, tracks, changedIDs, nil,
		func(cur, next *model.Library, ch *Change) error {
			if merge != nil {
				merge(cur, next, ch)
			}
			return nil
		}, true, scanComplete, flagOpt(forceRecovery))
}

// ReplaceDBWithTrackModelsMerging 在写库锁内把扫描结果与实时曲库合并：
// mergeTracks 以写锁内的 cur 和初始扫描结果 next 计算最终 tracks，避免扫描
// 启动快照覆盖扫描期间通过接口写入的人工标记、核对结论或改名记录。
// 任一回调返回错误时放弃本次提交，用于在锁内复核租约/取消状态。
func ReplaceDBWithTrackModelsMerging(next *model.Library, tracks []model.Track, changedIDs map[string]bool,
	mergeTracks func(cur, next *model.Library) ([]model.Track, error),
	merge func(cur, next *model.Library, ch *Change) error) error {
	return replaceDBWithTrackModels(next, tracks, changedIDs, mergeTracks, merge, false, false, false)
}

// ReplaceDBWithTrackModelsMergingForFullScan 是带损坏恢复的锁内合并版本；
// 只有 scanComplete 为 true 的完整扫描才能解除损坏保护并整库恢复；
// forceRecovery 为 true 时允许经过用户确认后越过不完整扫描保护。
func ReplaceDBWithTrackModelsMergingForFullScan(scanComplete bool, next *model.Library, tracks []model.Track, changedIDs map[string]bool,
	mergeTracks func(cur, next *model.Library) ([]model.Track, error),
	merge func(cur, next *model.Library, ch *Change) error, forceRecovery ...bool) error {
	return replaceDBWithTrackModels(next, tracks, changedIDs, mergeTracks, merge, true, scanComplete, flagOpt(forceRecovery))
}

func flagOpt(flags []bool) bool {
	return len(flags) > 0 && flags[0]
}

func trackModelTable(tracks []model.Track) map[string]model.Track {
	tbl := make(map[string]model.Track, len(tracks))
	for _, t := range tracks {
		tbl[t.ID] = t
	}
	return tbl
}

func replaceDBWithTrackModels(next *model.Library, tracks []model.Track, changedIDs map[string]bool,
	mergeTracks func(cur, next *model.Library) ([]model.Track, error),
	merge func(cur, next *model.Library, ch *Change) error, allowCorruptRecovery, scanComplete, forceRecovery bool) error {
	if next == nil {
		return fmt.Errorf("新曲库为空，拒绝替换")
	}
	next.Tracks = trackModelTable(tracks)
	return replaceDBWithMergeChange(next, func(cur, next *model.Library, ch *Change) error {
		if mergeTracks != nil {
			merged, err := mergeTracks(cur, next)
			if err != nil {
				return err
			}
			next.Tracks = trackModelTable(merged)
		}
		changeTrackModels(cur, next, changedIDs, ch)
		if merge != nil {
			if err := merge(cur, next, ch); err != nil {
				return err
			}
		}
		return nil
	}, allowCorruptRecovery, scanComplete, forceRecovery)
}

func changeTrackModels(cur, next *model.Library, changedIDs map[string]bool, ch *Change) {
	for id, t := range next.Tracks {
		if _, existed := cur.Tracks[id]; existed {
			if changedIDs != nil && !changedIDs[id] {
				continue
			}
			if changedIDs == nil {
				if t.Reused {
					continue
				}
			}
		}
		clean := t.Clone()
		clean.ClearReused()
		ch.SetTrack(id, clean)
	}
	for id := range cur.Tracks {
		if _, still := next.Tracks[id]; !still {
			ch.DelTrack(id)
		}
	}
}
