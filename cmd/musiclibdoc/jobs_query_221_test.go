package main

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
)

func TestApplyTrackSaveKeepsPrevIDUntilCallerClears(t *testing.T) {
	tracks := Obj{
		"old": Obj{"id": "old", "path": "/music/a.mp3"},
	}
	rec := Obj{
		"id": "new", "prev_id": "old", "path": "/music/b.mp3",
		"manual": Obj{"done": true},
	}

	jobs.ApplyTrackEntries(tracks, []jobs.TrackSaveEntry{{Rec: rec}})

	if _, ok := tracks["old"]; ok {
		t.Fatalf("should remove old record by prev_id: %v", tracks)
	}
	got, ok := tracks["new"].(Obj)
	if !ok {
		t.Fatalf("new record missing: %v", tracks)
	}
	if _, ok := got["prev_id"]; ok {
		t.Fatalf("persisted record must not contain prev_id: %v", got)
	}
	if rec["prev_id"] != "old" {
		t.Fatalf("caller must keep prev_id until save succeeds: %v", rec)
	}
	if got["path"] != "/music/b.mp3" {
		t.Fatalf("new record path wrong: %v", got)
	}
}

func TestApplyTrackSaveDoesNotMutateSourceRecord(t *testing.T) {
	tracks := Obj{}
	rec := Obj{"id": "new", "prev_id": "old", "manual": Obj{"done": true}}
	jobs.ApplyTrackEntries(tracks, []jobs.TrackSaveEntry{{Rec: rec}})
	if rec["id"] != "new" || rec["prev_id"] != "old" {
		t.Fatalf("source record changed unexpectedly: %v", rec)
	}
	if _, ok := rec["manual"].(Obj); !ok {
		t.Fatalf("source record lost manual field: %v", rec)
	}
}
