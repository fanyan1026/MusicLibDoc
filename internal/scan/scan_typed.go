package scan

import "github.com/fanyan1026/MusicLibDoc/internal/model"

// TypedTracks 返回本次扫描结果的类型化只读视图。
// ScanResult.Tracks 仍是 Obj，writer/jobs 的可变 map 语义不变；
// 新代码优先读这里，等调用方收口后再换结果字段。
func (r ScanResult) TypedTracks() []model.Track { return r.Tracks }

// ObjTracks 返回 jobs/writer 使用的可变 Obj 视图；没有 legacy 时按需转换。
func (r *ScanResult) ObjTracks() []Obj {
	if r.legacyTracks != nil {
		return r.legacyTracks
	}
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
