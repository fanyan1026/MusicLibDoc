package store

// 曲目行的 typed 读写边界：SQLite 仍以 Obj 行存储，但 store 对业务层提供
// model.Track；调用方不再需要自己持有 map[string]core.Obj。

import (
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
	c.SetTrack(id, t.ObjExact())
}
