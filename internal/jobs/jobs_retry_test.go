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

func TestBusyOfKindDetectsRunningFix(t *testing.T) {
	j := newTestJob()
	j.Kind = "fix"
	j.Status = "done"
	Default.Jobs[j.ID] = j
	defer delete(Default.Jobs, j.ID)
	if Default.BusyOfKind("fix") {
		t.Fatal("已结束的修复任务不应算占用")
	}
	j.Status = "running"
	if !Default.BusyOfKind("fix") {
		t.Fatal("运行中的修复任务必须算占用，否则重试会并发写同一批文件")
	}
	if Default.BusyOfKind("download") {
		t.Fatal("BusyOfKind 必须按任务类型区分")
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
	if _, err := RetryFailedJob(j.ID); err == nil {
		t.Fatal("运行中的任务不应允许重试失败项")
	}
}
