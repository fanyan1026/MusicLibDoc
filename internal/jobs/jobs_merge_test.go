package jobs

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestJobSettersAndAbort(t *testing.T) {
	j := newTestJob()
	j.SetStatus("running")
	j.SetStage("fix", "开始")
	j.Tick(50, "一半")
	j.SetTotal(10)
	j.SetSummary(core.Obj{"total": 10})
	j.setQPos(3)
	if j.GetStatus() != "running" || j.Stage != "fix" || j.Progress != 50 || j.Total != 10 || j.QPos != 3 {
		t.Fatalf("任务字段未写入: %+v", j.Snapshot())
	}
	if j.IdleFor() < 0 {
		t.Fatal("IdleFor 不应为负")
	}
	j.abort("boom")
	if j.GetStatus() != "error" || !j.Cancelled() || j.abortMsg != "boom" {
		t.Fatalf("abort 状态=%s cancel=%v msg=%s", j.GetStatus(), j.Cancelled(), j.abortMsg)
	}
	// 已进入终态后再 abort 不应覆盖原消息。
	j.abort("again")
	if j.abortMsg != "boom" {
		t.Fatalf("终态被重复覆盖: %s", j.abortMsg)
	}
}
