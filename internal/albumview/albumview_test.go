package albumview

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/state"
)

func TestSortTracksNumericTrackNo(t *testing.T) {
	got := SortTracks([]model.Track{
		{Name: "c", TrackNo: "1000", Disc: "1"},
		{Name: "a", TrackNo: "999", Disc: "1"},
		{Name: "b", TrackNo: "010", Disc: "1"},
	})
	if got[0].TrackNo != "010" || got[1].TrackNo != "999" || got[2].TrackNo != "1000" {
		t.Fatalf("曲号应按数值排序（999 在 1000 前），实际 %v/%v/%v", got[0].TrackNo, got[1].TrackNo, got[2].TrackNo)
	}
}

func TestSortTracksMultiDiscAndSlashTrackNo(t *testing.T) {
	got := SortTracks([]model.Track{
		{Name: "d2t1", Disc: "2", TrackNo: "1"},
		{Name: "d1t2", Disc: "1", TrackNo: "2/12"},
		{Name: "d1t1", Disc: "1/2", TrackNo: "1/12"},
		{Name: "d2t2", Disc: "2/2", TrackNo: "2/12"},
	})
	want := []string{"d1t1", "d1t2", "d2t1", "d2t2"}
	for i, w := range want {
		if got[i].Name != w {
			t.Fatalf("多碟排序第 %d 位应为 %s，实际 %v", i, w, got)
		}
	}
}

func TestIsSingleAlbum(t *testing.T) {
	if !IsSingleAlbum(model.Track{Display: state.Display{IsSingle: true}}, 3) {
		t.Fatal("显式 is_single 应判为单曲")
	}
	if !IsSingleAlbum(model.Track{}, 1) {
		t.Fatal("单轨且无 album_artist_tag 应判为单曲")
	}
	if IsSingleAlbum(model.Track{Display: state.Display{AlbumArtistTag: "周杰伦"}}, 1) {
		t.Fatal("带 album_artist_tag 的单轨不应判为单曲")
	}
	if IsSingleAlbum(model.Track{}, 2) {
		t.Fatal("多轨不应判为单曲")
	}
}
