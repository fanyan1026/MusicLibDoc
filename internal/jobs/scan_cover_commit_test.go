package jobs

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

func TestCopyScanTracksIsPureIndependentCopy(t *testing.T) {
	res := &scan.ScanResult{Tracks: []model.Track{{ID: "t1", Path: "/music/a.flac"}}}
	res.Tracks[0].CoverEmbeddedPath = "/cache/bad.jpg"
	res.Tracks[0].CoverHash = "hash"
	tracks := copyScanTracks(res)
	if len(tracks) != 1 || tracks[0].CoverEmbeddedPath != "/cache/bad.jpg" {
		t.Fatalf("纯复制阶段不应改动或清理封面字段：%#v", tracks)
	}
	tracks[0].Path = "/music/changed.flac"
	if res.Tracks[0].Path != "/music/a.flac" {
		t.Fatal("copyScanTracks 应返回独立副本")
	}
	if got := copyScanTracks(nil); got != nil {
		t.Fatalf("nil 结果应返回 nil：%v", got)
	}
	if got := flushScanCovers(nil); got != nil {
		t.Fatalf("nil 结果 flush 应返回 nil：%v", got)
	}
}

func TestFlushScanCoversCleansPlannedCopies(t *testing.T) {
	oldFlush := flushScanCoversFn
	t.Cleanup(func() { flushScanCoversFn = oldFlush })
	failed := map[string]bool{"/cache/bad.jpg": true}
	calls := 0
	flushScanCoversFn = func(res *scan.ScanResult) map[string]bool {
		calls++
		// 模拟 FlushEmbeddedCovers 就地清理 res.Tracks，并返回失败路径。
		scan.DropFailedEmbeddedCovers(res.Tracks, failed)
		return failed
	}
	tr := model.Track{ID: "t1", Path: "/music/a.flac"}
	tr.CoverEmbeddedPath = "/cache/bad.jpg"
	tr.CoverHash = "hash"
	res := &scan.ScanResult{Tracks: []model.Track{tr}}
	planned := copyScanTracks(res)
	other := copyScanTracks(res)

	gotFailed := flushScanCovers(res)
	if calls != 1 {
		t.Fatalf("flush 应只调用一次，实际 %d", calls)
	}
	if !gotFailed["/cache/bad.jpg"] {
		t.Fatalf("应返回失败封面集合：%v", gotFailed)
	}
	// 规划阶段已复制出多份切片，flush 之后必须统一清理失败封面引用。
	dropFailedScanCovers(gotFailed, planned, other)
	for name, tracks := range map[string][]model.Track{"res": res.Tracks, "planned": planned, "other": other} {
		if tracks[0].CoverEmbeddedPath != "" || tracks[0].CoverHash != "" {
			t.Fatalf("%s 切片中的失败封面未清理：%#v", name, tracks[0])
		}
	}
}
