package jobs

import (
	"testing"
)

func TestTrackIDsInAlbum(t *testing.T) {
	tempLibrary(t)
	if err := saveTestTrackObjs([]map[string]any{
		{"id": "a1", "album_id": "a"},
		{"id": "a2", "album_id": "a"},
		{"id": "b1", "album_id": "b"},
	}, nil); err != nil {
		t.Fatal(err)
	}
	ids := Default.TrackIDsInAlbum("a")
	if len(ids) != 2 || ids[0] != "a1" || ids[1] != "a2" {
		t.Fatalf("专辑曲目选择错误：%v", ids)
	}
	if got := Default.TrackIDsInAlbum("missing"); len(got) != 0 {
		t.Fatalf("不存在的专辑应返回空：%v", got)
	}
}
