package jobs

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
)

// 取消前已有落位但记账失败时，阶段文案必须点明记账失败，不能被「已取消」掩盖。
func TestOrganizeCancelledReportsLedgerFailure(t *testing.T) {
	j := NewManager().NewJob("整理入库", "organize")
	r := &organizeRun{
		j: j, cancelled: true, processed: 3, ledgerFailed: 2,
		items: []organize.Item{{}, {}, {}, {}, {}},
		sum:   organize.Summary{Placed: 2, Failed: 1, Unknown: 1},
	}
	r.finish()
	snap := j.Snapshot()
	if snap.Status != "cancelled" {
		t.Fatalf("取消收尾状态应为 cancelled，实际 %q", snap.Status)
	}
	if snap.MessageCode != "organize_cancelled_ledger_failed" {
		t.Fatalf("阶段消息码应点明记账失败，实际 %q（%s）", snap.MessageCode, snap.Message)
	}
	if got := core.NumOr(snap.Summary["ledger_failed"], 0); got != 2 {
		t.Fatalf("summary.ledger_failed 应为 2，实际 %v", got)
	}
}

// 没有记账失败时取消收尾保持原样，避免普通取消被误报成记账失败。
func TestOrganizeCancelledWithoutLedgerFailureKeepsPlainCopy(t *testing.T) {
	j := NewManager().NewJob("整理入库", "organize")
	r := &organizeRun{j: j, cancelled: true, processed: 1, items: []organize.Item{{}, {}}}
	r.finish()
	snap := j.Snapshot()
	if snap.Status != "cancelled" || snap.MessageCode != "organize_cancelled" {
		t.Fatalf("普通取消应保持 organize_cancelled/cancelled，实际 %q/%q", snap.Status, snap.MessageCode)
	}
}
