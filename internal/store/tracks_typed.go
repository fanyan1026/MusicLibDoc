package store

// 曲目行的 typed 读写边界：SQLite 仍以 Obj 行存储，但 store 对业务层提供
// model.Track；调用方不再需要自己持有 map[string]core.Obj。

import (
	"fmt"
	"sort"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// TrackModels 返回曲库曲目的 typed 快照，按 ID 排序保证结果稳定。
func TrackModels(db Obj) []model.Track {
	raw, _ := db["tracks"].(Obj)
	out := make([]model.Track, 0, len(raw))
	for _, v := range raw {
		rec, ok := v.(Obj)
		if !ok {
			continue
		}
		out = append(out, model.TrackFromObj(rec))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// DbTracksChange 在写锁内提供 typed 曲目快照与显式变更集。
// 回调只能通过 ch 登记改动；不要修改传入的 db/tracks。
func DbTracksChange(fn func(db Obj, tracks []model.Track, ch *Change)) error {
	return DbChange(func(db Obj, ch *Change) {
		fn(db, TrackModels(db), ch)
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
// 时按 reused 标记推断哪些行需要写。merge 只负责 albums/meta 等非曲目字段。
func ReplaceDBWithTrackModels(db Obj, tracks []model.Track, changedIDs map[string]bool,
	merge func(cur, next Obj, ch *Change)) error {
	return replaceDBWithTrackModels(db, tracks, changedIDs, merge, false)
}

// ReplaceDBWithTrackModelsForFullScan 允许在损坏保护下用完整扫描恢复曲库。
func ReplaceDBWithTrackModelsForFullScan(db Obj, tracks []model.Track, changedIDs map[string]bool,
	merge func(cur, next Obj, ch *Change)) error {
	return replaceDBWithTrackModels(db, tracks, changedIDs, merge, true)
}

func replaceDBWithTrackModels(db Obj, tracks []model.Track, changedIDs map[string]bool,
	merge func(cur, next Obj, ch *Change), allowCorruptRecovery bool) error {
	if db == nil {
		return fmt.Errorf("新曲库为空，拒绝替换")
	}
	db["tracks"] = trackModelsToObj(tracks)
	return replaceDBWithMergeChange(db, func(cur, next Obj, ch *Change) {
		changeTrackModels(cur, next, changedIDs, ch)
		if merge != nil {
			merge(cur, next, ch)
		}
	}, allowCorruptRecovery)
}

func trackModelsToObj(tracks []model.Track) Obj {
	out := make(Obj, len(tracks))
	for _, t := range tracks {
		out[t.ID] = t.ObjExact()
	}
	return out
}

func changeTrackModels(cur, next Obj, changedIDs map[string]bool, ch *Change) {
	curBy := make(map[string]model.Track, len(cur))
	for _, t := range TrackModels(cur) {
		curBy[t.ID] = t
	}
	nextBy := make(map[string]model.Track, len(next))
	for _, t := range TrackModels(next) {
		nextBy[t.ID] = t
	}
	for id, t := range nextBy {
		_, existed := curBy[id]
		if existed {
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
	for id := range curBy {
		if _, still := nextBy[id]; !still {
			ch.DelTrack(id)
		}
	}
}
