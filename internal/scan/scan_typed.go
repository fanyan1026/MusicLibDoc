package scan

import "github.com/fanyan1026/MusicLibDoc/internal/model"

// TypedTracks 返回本次扫描结果的类型化视图。
func (r ScanResult) TypedTracks() []model.Track { return r.Tracks }

// ObjTracks 返回独立的 Obj 快照。修改返回值不会回写 Tracks；需要落库时
// 用 model.TrackFromObj 显式转换，避免两个视图共享同一张 map。
func (r ScanResult) ObjTracks() []Obj {
	out := make([]Obj, 0, len(r.Tracks))
	for _, rec := range r.Tracks {
		out = append(out, rec.Obj())
	}
	return out
}

func modelTracks(objs []Obj) []model.Track {
	out := make([]model.Track, 0, len(objs))
	for _, rec := range objs {
		out = append(out, model.TrackFromObj(rec))
	}
	return out
}
