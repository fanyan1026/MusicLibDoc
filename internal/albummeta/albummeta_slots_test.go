package albummeta

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func TestTrackSlotMapStrong(t *testing.T) {
	meta := model.Album{Extra: map[string]any{
		"songs":      []interface{}{"晴天", "七里香"},
		"songs_meta": []interface{}{map[string]any{"id": "s1", "name": "晴天", "duration": 269.0}, map[string]any{"id": "s2", "name": "七里香", "duration": 299.0}},
	}}
	tracks := []model.Track{
		codec.TrackFromObj(map[string]any{"id": "t2", "track_no": "02", "title": "七里香", "duration": 299.0}),
		codec.TrackFromObj(map[string]any{"id": "t1", "track_no": "01", "title": "晴天", "duration": 269.0}),
	}
	out, kind := TrackSlotMap(tracks, meta)
	if kind != "strong" || len(out) != 2 {
		t.Fatalf("kind=%q out=%d, want strong/2", kind, len(out))
	}
	if got := out["t1"]; got.No != 1 || got.SongID != "s1" || got.How != "strong" {
		t.Fatalf("t1 槽位=%v", got)
	}
	if got := out["t2"]; got.No != 2 || got.SongID != "s2" {
		t.Fatalf("t2 槽位=%v", got)
	}
}

func TestTrackSlotMapNoSongs(t *testing.T) {
	out, kind := TrackSlotMap([]model.Track{codec.TrackFromObj(map[string]any{"id": "t1", "title": "晴天"})}, model.Album{})
	if kind != "no_songs" || len(out) != 0 {
		t.Fatalf("kind=%q out=%v", kind, out)
	}
}
