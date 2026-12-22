package albummeta

import (
	"testing"
)

func TestTrackSlotMapStrong(t *testing.T) {
	meta := Obj{
		"songs":      []interface{}{"晴天", "七里香"},
		"songs_meta": []interface{}{Obj{"id": "s1", "name": "晴天", "duration": 269.0}, Obj{"id": "s2", "name": "七里香", "duration": 299.0}},
	}
	tracks := []Obj{
		{"id": "t2", "track_no": "02", "title": "七里香", "duration": 299.0},
		{"id": "t1", "track_no": "01", "title": "晴天", "duration": 269.0},
	}
	out, kind := TrackSlotMap(tracks, meta)
	if kind != "strong" || len(out) != 2 {
		t.Fatalf("kind=%q out=%d, want strong/2", kind, len(out))
	}
	if got := out["t1"]; got["no"] != 1 || got["song_id"] != "s1" || got["how"] != "strong" {
		t.Fatalf("t1 槽位=%v", got)
	}
	if got := out["t2"]; got["no"] != 2 || got["song_id"] != "s2" {
		t.Fatalf("t2 槽位=%v", got)
	}
}

func TestTrackSlotMapNoSongs(t *testing.T) {
	out, kind := TrackSlotMap([]Obj{{"id": "t1", "title": "晴天"}}, Obj{})
	if kind != "no_songs" || len(out) != 0 {
		t.Fatalf("kind=%q out=%v", kind, out)
	}
}
