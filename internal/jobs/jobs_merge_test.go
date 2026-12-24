package jobs

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestSetSummaryClonesInput(t *testing.T) {
	j := newTestJob()
	sum := model.NoteParams{"total": 3, "nested": map[string]any{"done": 1}}
	j.SetSummary(sum)
	// 调用方在发布后继续改写原 map 与嵌套容器，不应影响任务摘要。
	sum["total"] = 999
	sum["nested"].(map[string]any)["done"] = 999
	snap := j.Snapshot()
	if core.NumOr(snap.Summary["total"], -1) != 3 {
		t.Fatalf("SetSummary 应保存独立副本，实际 total=%v", snap.Summary["total"])
	}
	nested, ok := snap.Summary["nested"].(map[string]any)
	if !ok || core.NumOr(nested["done"], -1) != 1 {
		t.Fatalf("嵌套 map 也应深拷贝，实际 %#v", snap.Summary["nested"])
	}
}

func TestJobSettersAndAbort(t *testing.T) {
	j := newTestJob()
	j.SetStatus("running")
	j.SetStage("fix", "开始")
	j.Tick(50, "一半")
	j.SetTotal(10)
	j.SetSummary(map[string]any{"total": 10})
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
