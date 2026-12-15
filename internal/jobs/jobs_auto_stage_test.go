package jobs

// 全自动修复阶段的边界：关掉本地修复直接过、预检模式按进入时快照取数、
// 取消时摘要保留已完成计数。这些分支以前只有真任务才走。

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestFixStageSkipsWhenLocalFixOff(t *testing.T) {
	useTempStore(t)
	a := &autoRun{req: core.Obj{}, cfg: core.Obj{}, doLocalFix: false}
	if !a.fixStage() {
		t.Fatalf("关掉本地修复时应直接进入后续阶段（返回 true）")
	}
}

func TestFixSourceDryRunUsesScopedSnapshot(t *testing.T) {
	useTempStore(t)
	a := &autoRun{
		req: core.Obj{"ids": []string{"t1", "t3"}}, cfg: core.Obj{}, dryRun: true,
		scoped: true, trackIDs: []string{"t1", "t3"},
		source: []core.Obj{{"id": "t1"}, {"id": "t2"}, {"id": "t3"}},
	}
	got := a.fixSource()
	if len(got) != 2 {
		t.Fatalf("预检 + 指定范围应只留范围内的曲目：%d", len(got))
	}
	if got[0]["id"] != "t1" || got[1]["id"] != "t3" {
		t.Fatalf("保留的曲目不对：%v", got)
	}
}

func TestFixTargetsSkipsTracksWithoutActions(t *testing.T) {
	useTempStore(t)
	a := &autoRun{req: core.Obj{}, cfg: core.Obj{}}
	if targets := a.fixTargets([]core.Obj{{"id": "t1"}, {"id": "t2"}}); len(targets) != 0 {
		t.Fatalf("没有可修复动作时不该产出目标：%v", targets)
	}
}

func TestFlushFixEmptyBatchIsNoop(t *testing.T) {
	useTempStore(t)
	a := &autoRun{req: core.Obj{}, cfg: core.Obj{}}
	a.flushFix(&fixBatch{})
	if a.fixed != 0 || a.saveFailed != 0 {
		t.Fatalf("空批次不该改计数：fixed=%d saveFailed=%d", a.fixed, a.saveFailed)
	}
}

func TestCancelKeepsCompletedCounts(t *testing.T) {
	useTempStore(t)
	j := NewJobC("自动刮削（3 首）", "auto", "auto_scrape_job", core.Obj{"n": 3})
	a := &autoRun{
		req: core.Obj{}, cfg: core.Obj{}, j: j,
		source: []core.Obj{{"id": "t1"}, {"id": "t2"}, {"id": "t3"}},
		got:    2, fixed: 1,
	}
	a.cancel()
	view := j.Snapshot()
	sum, _ := view["summary"].(core.Obj)
	if sum == nil {
		t.Fatalf("取消后应写入摘要：%v", view)
	}
	if core.NumOr(sum["tracks"], 0) != 3 {
		t.Fatalf("摘要应记录作用域曲目数：%v", sum)
	}
	if core.NumOr(sum["downloaded"], 0) != 2 {
		t.Fatalf("取消不该丢失已完成计数：%v", sum)
	}
}
