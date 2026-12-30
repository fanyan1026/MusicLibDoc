package app

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func appSaveTracks(recs, bases []map[string]any) error {
	return library.Tracks.SaveTracks(codec.TracksFromObj(recs), codec.TracksFromObj(bases))
}

func appTrackObj(id string) map[string]any {
	t, ok := library.Tracks.GetTrack(id)
	if !ok {
		return nil
	}
	return codec.Obj(t)
}

type stubRepo struct{ rec map[string]any }

func (r stubRepo) ListTracks() []model.Track {
	return []model.Track{codec.TrackFromObj(core.CopyObj(r.rec))}
}
func (r stubRepo) GetTrack(id string) (model.Track, bool) {
	if core.Str(r.rec["id"]) == id {
		return codec.TrackFromObj(core.CopyObj(r.rec)), true
	}
	return model.Track{}, false
}
func (r stubRepo) Each(fn func(model.Track)) {
	fn(codec.TrackFromObj(core.CopyObj(r.rec)))
}
func (r stubRepo) SaveTracks(recs, bases []model.Track) error             { return nil }
func (r stubRepo) LrcPathOK(model.Track) bool                             { return true }
func (r stubRepo) CurrentLrcPaths(extra *model.Library) map[string]string { return map[string]string{} }

func TestNewWithTracksInjectsRepository(t *testing.T) {
	svc := NewWithTracks(stubRepo{rec: map[string]any{"id": "t1", "name": "注入曲目"}})
	list := svc.Catalog.Tracks(false)
	if len(list) != 1 || list[0].Name != "注入曲目" {
		t.Fatalf("注入仓储未被使用：%v", list)
	}
	if svc.core.repo() == nil {
		t.Fatal("repo 不应为空")
	}
	if empty := NewWithTracks(nil); empty.core.repo() == nil {
		t.Fatal("nil 仓储应回退默认")
	}
}
