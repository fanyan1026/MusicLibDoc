package library

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func TestTypedRepositoryListGetSave(t *testing.T) {
	tempLibrary(t)
	Tracks.SaveTracks([]model.Track{codec.TrackFromObj(map[string]any{"id": "t1", "title": "旧标题", "custom": "keep"})}, nil)
	tr := Tracks
	list := tr.ListTracks()
	if len(list) != 1 || list[0].ID != "t1" || list[0].Title != "旧标题" {
		t.Fatalf("ListTracks=%#v", list)
	}
	rec, ok := tr.GetTrack("t1")
	if !ok || rec.ID != "t1" {
		t.Fatalf("GetTrack=%#v ok=%v", rec, ok)
	}
	rec.Title = "新标题"
	if err := tr.SaveTracks([]model.Track{rec}, nil); err != nil {
		t.Fatal(err)
	}
	got, ok := Tracks.GetTrack("t1")
	if !ok || codec.Obj(got)["custom"] != "keep" || got.Title != "新标题" {
		t.Fatalf("typed 保存丢字段：%v ok=%v", codec.Obj(got), ok)
	}
	if _, ok := tr.GetTrack("missing"); ok {
		t.Fatal("不存在的 id 应返回 false")
	}
}
