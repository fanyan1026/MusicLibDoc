package store

// 曲目与专辑行的 typed 读写边界：SQLite 仍以 Obj 行存储，但 store 对业务层提供
// model.Library / model.Track，调用方不再自己持有整库 map。

import (
	"fmt"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// DbTracksChange 在写锁内提供 typed 曲目快照与显式变更集。
// 回调只能通过 ch 登记改动；不要修改传入的 lib/tracks。
func DbTracksChange(fn func(lib *model.Library, tracks []model.Track, ch *Change)) error {
	return DbChange(func(lib *model.Library, ch *Change) {
		fn(lib, lib.TrackList(), ch)
	})
}

// SetTrackModel 用 typed 曲目登记写入；清空字段会同时从旧行删除。
func (c *Change) SetTrackModel(t model.Track) {
	id := t.ID
	if id == "" {
		id = core.Str(t.ObjExact()["id"])
	}
	c.ensure()
	cp := model.TrackFromObj(t.ObjExact())
	c.Tracks[id] = &cp
}

// ReplaceDBWithTrackModels 用 typed 曲目列表替换/合并曲库；changedIDs 为 nil
// 时按 reused 标记推断哪些行需要写。next 是扫描拼出的新库（tracks 之外的
// 字段由调用方填好），merge 负责 albums/meta 等非曲目字段的变更登记。
func ReplaceDBWithTrackModels(next *model.Library, tracks []model.Track, changedIDs map[string]bool,
	merge func(cur, next *model.Library, ch *Change)) error {
	return replaceDBWithTrackModels(next, tracks, changedIDs, merge, false)
}

// ReplaceDBWithTrackModelsForFullScan 允许在损坏保护下用完整扫描恢复曲库。
func ReplaceDBWithTrackModelsForFullScan(next *model.Library, tracks []model.Track, changedIDs map[string]bool,
	merge func(cur, next *model.Library, ch *Change)) error {
	return replaceDBWithTrackModels(next, tracks, changedIDs, merge, true)
}

func replaceDBWithTrackModels(next *model.Library, tracks []model.Track, changedIDs map[string]bool,
	merge func(cur, next *model.Library, ch *Change), allowCorruptRecovery bool) error {
	if next == nil {
		return fmt.Errorf("新曲库为空，拒绝替换")
	}
	tbl := make(map[string]model.Track, len(tracks))
	for _, t := range tracks {
		tbl[t.ID] = t
	}
	next.Tracks = tbl
	return replaceDBWithMergeChange(next, func(cur, next *model.Library, ch *Change) {
		changeTrackModels(cur, next, changedIDs, ch)
		if merge != nil {
			merge(cur, next, ch)
		}
	}, allowCorruptRecovery)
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
		ch.SetTrack(id, o)
	}
	for id := range cur.Tracks {
		if _, still := next.Tracks[id]; !still {
			ch.DelTrack(id)
		}
	}
}
