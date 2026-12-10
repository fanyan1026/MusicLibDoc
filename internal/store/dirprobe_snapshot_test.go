package store

import (
	"testing"
	"time"
)

// DirProbeSnapshot 必须在同一把锁内取结果、时间和状态：分开调用时，体检刚完成
// 或刚被 MarkDirProbeStale 清理的瞬间会读到「空结果 + 有时间」/「有结果 + 零时间」，
// 前端会短暂显示「已体检但没有结果」或旧结果。
func TestDirProbeSnapshotIsConsistent(t *testing.T) {
	dirProbeMu.Lock()
	oldResults, oldAt := dirProbeResults, dirProbeAt
	dirProbeResults = []DirProbe{{
		Dir:      "/music/a",
		Readable: true,
		Failed: []DirProbeFailure{
			{Dir: "/music/a/x", Reason: "无读取权限"},
			{Dir: "/music/a/y", Reason: "无读取权限"},
			{Dir: "/music/a/z", Reason: "无读取权限"},
		},
	}}
	dirProbeAt = time.Unix(1700000000, 0)
	dirProbeMu.Unlock()
	defer func() {
		dirProbeMu.Lock()
		dirProbeResults, dirProbeAt = oldResults, oldAt
		dirProbeMu.Unlock()
	}()

	results, at, running := DirProbeSnapshot(2)
	if len(results) != 1 || len(results[0].Failed) != 2 {
		t.Fatalf("limit 应截断失败清单，实际 %+v", results)
	}
	if results[0].FailedTotal != 3 || !results[0].FailedTruncated {
		t.Fatalf("截断后仍要保留真实总数与标记：%+v", results[0])
	}
	if !at.Equal(time.Unix(1700000000, 0)) {
		t.Fatalf("完成时间应随结果一起返回，实际 %v", at)
	}
	if running {
		t.Fatal("未启动体检时 running 应为 false")
	}

	// limit<=0 表示不截断。
	if all, _, _ := DirProbeSnapshot(0); len(all[0].Failed) != 3 || all[0].FailedTruncated {
		t.Fatalf("limit<=0 不应截断，实际 %+v", all[0])
	}
}
