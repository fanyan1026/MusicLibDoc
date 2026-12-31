package jobs

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

func TestPrepareScanCommitFlushesBeforeCopying(t *testing.T) {
	oldFlush := flushScanCovers
	t.Cleanup(func() { flushScanCovers = oldFlush })
	failed := map[string]bool{"/cache/bad.jpg": true}
	calls := 0
	flushScanCovers = func(res *scan.ScanResult) map[string]bool {
		calls++
		// 模拟 FlushEmbeddedCovers 就地清理 res.Tracks，并返回失败路径。
		scan.DropFailedEmbeddedCovers(res.Tracks, failed)
		return failed
	}
	res := &scan.ScanResult{Tracks: []model.Track{{
		ID: "t1", Path: "/music/a.flac",
	}}}
	res.Tracks[0].CoverEmbeddedPath = "/cache/bad.jpg"
	res.Tracks[0].CoverHash = "hash"

	tracks, gotFailed := prepareScanCommit(res)
	if calls != 1 {
		t.Fatalf("flush 应只调用一次，实际 %d", calls)
	}
	if len(tracks) != 1 || tracks[0].CoverEmbeddedPath != "" || tracks[0].CoverHash != "" {
		t.Fatalf("返回的提交切片应已清理失败封面：%#v", tracks)
	}
	if !gotFailed["/cache/bad.jpg"] {
		t.Fatalf("应返回失败封面集合：%v", gotFailed)
	}
	// 返回值必须是独立副本：调用方再改切片不能影响扫描结果本身。
	tracks[0].Path = "/music/changed.flac"
	if res.Tracks[0].Path != "/music/a.flac" {
		t.Fatal("prepareScanCommit 应返回独立副本")
	}
	if tracks, failed := prepareScanCommit(nil); tracks != nil || failed != nil {
		t.Fatalf("nil 结果应返回 nil：%v %v", tracks, failed)
	}
}
