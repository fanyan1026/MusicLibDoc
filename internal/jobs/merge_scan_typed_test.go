package jobs

import (
	"reflect"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestTypedScanMergeMatchesMapMerge(t *testing.T) {
	cur := core.Obj{"tracks": core.Obj{
		"a": core.Obj{"id": "a", "path": "/a.mp3", "title": "旧标题", "manual": true,
			"auto_sig": "s1", "auto_try": 2},
		"b": core.Obj{"id": "b", "path": "/b.mp3", "status": "ok"},
	}}
	next := core.Obj{"tracks": core.Obj{
		"a": core.Obj{"id": "a", "path": "/a.mp3", "title": "新标题", "cover_embedded": "x"},
		"b": core.Obj{"id": "b", "path": "/b.mp3", "status": "warn", "reused": true},
		"c": core.Obj{"id": "c", "path": "/missing.mp3", "status": "ok"},
	}}
	curModels := typedTracksFromObj(t, store.DbTracks(cur))
	nextModels := typedTracksFromObj(t, store.DbTracks(next))

	mapNext := core.CopyObj(next)
	mergeScanWithCurrentFiles(core.CopyObj(cur), mapNext, 100, nil, nil)
	typedNext := mergeScanWithCurrentFilesModels(curModels, nextModels, 100, nil, nil)

	got := map[string]core.Obj{}
	for _, tr := range typedNext {
		got[tr.ID] = tr.Obj()
	}
	for id, rec := range store.DbTracks(mapNext) {
		if !reflect.DeepEqual(got[id], rec) {
			t.Fatalf("%s typed merge 与 map merge 不一致：\ntyped=%v\nmap=%v", id, got[id], rec)
		}
	}
	if len(got) != len(store.DbTracks(mapNext)) {
		t.Fatalf("记录数不一致：typed=%d map=%d", len(got), len(store.DbTracks(mapNext)))
	}
}

func typedTracksFromObj(t *testing.T, tracks core.Obj) []model.Track {
	t.Helper()
	out := make([]model.Track, 0, len(tracks))
	for id, raw := range tracks {
		rec, ok := raw.(core.Obj)
		if !ok {
			continue
		}
		tr := model.TrackFromObj(rec)
		if tr.ID == "" {
			tr.ID = id
		}
		out = append(out, tr)
	}
	return out
}
