package library

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// TypedTrackRepository 是 TrackRepository 的类型化视图。
// 旧 map 调用方继续用 TrackRepository；新代码/主链逐步改用这里。
type TypedTrackRepository interface {
	ListTracks() []model.Track
	GetTrack(id string) (model.Track, bool)
	SaveTracks(recs, bases []model.Track) error
}

// Typed 返回默认仓储的类型化视图。
func Typed() TypedTrackRepository { return trackRepo{} }

func (trackRepo) ListTracks() []model.Track {
	recs := trackRepo{}.List()
	out := make([]model.Track, 0, len(recs))
	for _, rec := range recs {
		out = append(out, model.TrackFromObj(rec))
	}
	return out
}

func (trackRepo) GetTrack(id string) (model.Track, bool) {
	rec := trackRepo{}.Get(id)
	if rec == nil {
		return model.Track{}, false
	}
	return model.TrackFromObj(rec), true
}

func (trackRepo) SaveTracks(recs, bases []model.Track) error {
	objs := make([]core.Obj, 0, len(recs))
	for _, rec := range recs {
		objs = append(objs, rec.Obj())
	}
	old := make([]core.Obj, 0, len(bases))
	for _, base := range bases {
		old = append(old, base.Obj())
	}
	return trackRepo{}.SaveBatch(objs, old)
}
