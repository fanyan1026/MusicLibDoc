package library

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestApplyTrackSaveKeepsPrevIDUntilCallerClears(t *testing.T) {
	tracks := map[string]model.Track{
		"old": model.TrackFromObj(map[string]any{"id": "old", "path": "/music/a.mp3"}),
	}
	rec := model.TrackFromObj(map[string]any{
		"id": "new", "prev_id": "old", "path": "/music/b.mp3",
		"manual": map[string]any{"done": true},
	})

	applyPlannedTrackEntries(tracks, []saveEntry{{Rec: rec}})

	if _, ok := tracks["old"]; ok {
		t.Fatalf("should remove old record by prev_id: %v", tracks)
	}
	gotTrack, ok := tracks["new"]
	if !ok {
		t.Fatalf("new record missing: %v", tracks)
	}
	got := gotTrack.Obj()
	if _, ok := got["prev_id"]; ok {
		t.Fatalf("persisted record must not contain prev_id: %v", got)
	}
	if rec.Extra["prev_id"] != "old" {
		t.Fatalf("caller must keep prev_id until save succeeds: %v", rec.Extra)
	}
	if got["path"] != "/music/b.mp3" {
		t.Fatalf("new record path wrong: %v", got)
	}
}

func TestApplyTrackSaveDoesNotMutateSourceRecord(t *testing.T) {
	tracks := map[string]model.Track{}
	rec := model.TrackFromObj(map[string]any{"id": "new", "prev_id": "old", "manual": map[string]any{"done": true}})
	applyPlannedTrackEntries(tracks, []saveEntry{{Rec: rec}})
	if rec.ID != "new" || rec.Extra["prev_id"] != "old" {
		t.Fatalf("source record changed unexpectedly: %+v", rec)
	}
	if _, ok := rec.Extra["manual"].(map[string]any); !ok {
		t.Fatalf("source record lost manual field: %v", rec.Extra)
	}
}

// applyPlannedTrackEntries 直接复用生产保存路径的 planTrackEntries，
// 只把结果写进内存快照，供断言 prev_id 处理。
func applyPlannedTrackEntries(tracks map[string]model.Track, entries []saveEntry) {
	sets, dels := planTrackEntries(tracks, entries)
	for id := range dels {
		delete(tracks, id)
	}
	for id, rec := range sets {
		tracks[id] = rec
	}
}
