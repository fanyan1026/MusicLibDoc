package jobs_test

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
)

func TestDropQueuedRemovesCancelledQueueEntry(t *testing.T) {
	m := &jobs.Manager{Jobs: map[string]*jobs.Job{}, Running: map[string]*jobs.Job{}}
	a := &jobs.Job{ID: "a", Status: "queued"}
	b := &jobs.Job{ID: "b", Status: "queued"}
	m.Jobs["a"] = a
	m.Jobs["b"] = b
	m.Queue = []*jobs.Job{a, b}
	m.DropQueued("a")
	if len(m.Queue) != 1 || m.Queue[0].ID != "b" {
		t.Fatalf("取消的排队任务必须移出队列：%v", m.Queue)
	}
}

func TestReleaseQueuedSlotsOnlyReleasesOwnSlots(t *testing.T) {
	jobs.ScanJobBusy.Store(false)
	jobs.AutoJobBusy.Store(false)
	j := &jobs.Job{Kind: "auto"}
	j.HoldsAutoSlot.Store(true)
	j.HoldsScanSlot.Store(true)
	j.ReleaseQueuedSlots()
	if jobs.AutoJobBusy.Load() || jobs.ScanJobBusy.Load() {
		t.Fatalf("持有槽位的任务取消后应释放两个槽位")
	}
	other := &jobs.Job{Kind: "fix"}
	jobs.AutoJobBusy.Store(false)
	jobs.ScanJobBusy.Store(false)
	other.ReleaseQueuedSlots()
	if jobs.AutoJobBusy.Load() || jobs.ScanJobBusy.Load() {
		t.Fatalf("非扫描/自动任务不应意外占用槽位")
	}
}
