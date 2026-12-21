package scan

import "github.com/fanyan1026/MusicLibDoc/internal/model"

// TypedTracks 返回本次扫描结果的类型化只读视图。
// ScanResult.Tracks 仍是 Obj，writer/jobs 的可变 map 语义不变；
// 新代码优先读这里，等调用方收口后再换结果字段。
func (r ScanResult) TypedTracks() []model.Track {
	out := make([]model.Track, 0, len(r.Tracks))
	for _, rec := range r.Tracks {
		out = append(out, model.TrackFromObj(rec))
	}
	return out
}
