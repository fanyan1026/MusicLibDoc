package store

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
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
