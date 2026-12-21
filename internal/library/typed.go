package library

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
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
	out := make([]model.Track, 0)
	trackRepo{}.walkTracks(func(t model.Track) {
		out = append(out, t.Clone())
	})
	return out
}

func (trackRepo) GetTrack(id string) (model.Track, bool) {
	var rec model.Track
	found := false
	store.DbRead(func(lib *model.Library) {
		if t, ok := lib.Tracks[id]; ok {
			rec, found = t.Clone(), true
			return
		}
		// 与 Get 保持一致：旧库键与记录 id 不一致时按排序后的第一条匹配返回。
		for _, key := range sortedTrackKeys(store.DataVersion(), lib.Tracks) {
			if t, ok := lib.Tracks[key]; ok && t.ID == id {
				rec, found = t.Clone(), true
				return
			}
		}
	})
	return rec, found
}

func (trackRepo) SaveTracks(recs, bases []model.Track) error {
	if len(recs) == 0 {
		return nil
	}
	entries := make([]saveEntry, 0, len(recs))
	for i, rec := range recs {
		var base core.Obj
		if i < len(bases) {
			base = bases[i].Obj()
		}
		entries = append(entries, saveEntry{Rec: rec.Obj(), Base: base})
	}
	return saveTrackEntries(entries)
}
