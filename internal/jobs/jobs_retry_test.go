package jobs

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestFailedIDsFromSummary(t *testing.T) {
	sum := core.Obj{
		"failed": []interface{}{
			core.Obj{"id": "t1"},
			core.Obj{"id": "t1"},
			core.Obj{"id": "t2"},
		},
		"failed_detail": core.Obj{"a1": "平台未找到", "a2": "保存失败"},
	}
	tracks, albums := failedIDs(sum)
	if len(tracks) != 2 || tracks[0] != "t1" || tracks[1] != "t2" {
		t.Fatalf("失败曲目=%v", tracks)
	}
	if len(albums) != 2 {
		t.Fatalf("失败专辑=%v", albums)
	}
}

func TestFixJobBusyIsExclusive(t *testing.T) {
	FixJobBusy.Store(false)
	defer FixJobBusy.Store(false)
	if !FixJobBusy.CompareAndSwap(false, true) {
		t.Fatal("修复槽位空闲时应能抢到")
	}
	if FixJobBusy.CompareAndSwap(false, true) {
		t.Fatal("已有修复任务时不能再次抢到，否则重试会并发写同一批文件")
	}
	FixJobBusy.Store(false)
	if !FixJobBusy.CompareAndSwap(false, true) {
		t.Fatal("修复结束后槽位必须能再次抢到")
	}
}

func TestRetryFailedJobRequiresTerminalState(t *testing.T) {
	j := newTestJob()
	j.Kind = "fix"
	j.Status = "running"
	j.Request = core.Obj{"ids": []interface{}{"t1"}}
	j.Summary = core.Obj{"failed": []interface{}{core.Obj{"id": "t1"}}}
	Default.Jobs[j.ID] = j
	defer delete(Default.Jobs, j.ID)
	if _, err := Default.RetryFailedJob(j.ID); err == nil {
		t.Fatal("运行中的任务不应允许重试失败项")
	}
}
