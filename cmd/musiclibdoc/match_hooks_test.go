package main

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/match"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestMatchTrackSlotMapAdapter(t *testing.T) {
	tracks := []model.Track{{ID: "t1", Title: "歌", TrackNo: "1"}}
	meta := match.AlbumMeta{
		ID: "100", Source: "网易云", Manual: true,
		Songs:     []string{"歌"},
		SongsMeta: []core.SongMeta{{ID: "s1", Name: "歌", Duration: 200}},
	}
	slots, _ := matchTrackSlotMap(tracks, meta)
	slot := slots["t1"]
	if slot == nil || slot.No != 1 || slot.Title != "歌" || slot.SongID != "s1" || slot.Duration != 200 {
		t.Fatalf("类型化槽位适配错误：%#v", slot)
	}
}
