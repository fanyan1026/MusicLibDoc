package repo

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

// 内存回退排序必须读 typed Track.Disc；以前读 Extra["disc"] 恒为 0，
// 会把第二张碟的曲目排到第一张碟前面，与 SQLite 查询结果不一致。
func TestMemoryTrackLessUsesTypedDisc(t *testing.T) {
	disc2 := model.Track{ID: "b", AlbumDir: "album", Disc: "2", TrackNo: "01"}
	disc1 := model.Track{ID: "a", AlbumDir: "album", Disc: "1", TrackNo: "01"}
	if !memoryTrackLess(disc1, disc2) || memoryTrackLess(disc2, disc1) {
		t.Fatalf("应按 Disc 排序：disc1<disc2 应为 true")
	}
	// Disc 相同再看曲号，Disc 为空与 0 等价。
	d1 := model.Track{ID: "a", AlbumDir: "album", TrackNo: "01"}
	d10 := model.Track{ID: "b", AlbumDir: "album", TrackNo: "10"}
	if !memoryTrackLess(d1, d10) {
		t.Fatalf("碟号都缺失时应继续按曲号排序")
	}
}

// JSON 回退的最终 tie-break 必须用曲库 map 键（SQLite 的 tkey），
// 不能拿记录里的 Track.ID 凑数；两者不一致时排序要跟 SQLite 一样按 map 键。
func TestQueryTracksMemoryTieBreakUsesMapKey(t *testing.T) {
	trackA := codec.TrackFromObj(map[string]any{
		"id": "zzz", "album_dir": "/music/album", "album_name": "专辑", "title": "同名", "track_no": "1",
	})
	trackB := codec.TrackFromObj(map[string]any{
		"id": "aaa", "album_dir": "/music/album", "album_name": "专辑", "title": "同名", "track_no": "1",
	})
	lib := &model.Library{Tracks: map[string]model.Track{"k-a": trackA, "k-b": trackB}}
	res := queryTracksMemory(lib, TrackPageQuery{Page: 1, PageSize: 10}, TrackPageResult{Page: 1, PageSize: 10})
	if len(res.Tracks) != 2 {
		t.Fatalf("应返回两条曲目，实际 %d", len(res.Tracks))
	}
	if res.Tracks[0].ID != "zzz" {
		t.Fatalf("应按 map 键 k-a 排前（记录 id=zzz），实际顺序 %q, %q", res.Tracks[0].ID, res.Tracks[1].ID)
	}
}
