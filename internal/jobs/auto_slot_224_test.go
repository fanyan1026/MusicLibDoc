package jobs

import "testing"

func TestDropQueuedRemovesCancelledQueueEntry(t *testing.T) {
	m := &Manager{Jobs: map[string]*Job{}, Running: map[string]*Job{}}
	a := &Job{ID: "a", Status: "queued"}
	b := &Job{ID: "b", Status: "queued"}
	m.Jobs["a"] = a
	m.Jobs["b"] = b
	m.Queue = []*Job{a, b}
	m.DropQueued("a")
	if len(m.Queue) != 1 || m.Queue[0].ID != "b" {
		t.Fatalf("取消的排队任务必须移出队列：%v", m.Queue)
	}
}

func TestReleaseQueuedSlotsOnlyReleasesOwnSlots(t *testing.T) {
	ScanJobBusy.Store(false)
	lease, ok := AutoJobBusy.TryAcquire("auto")
	if !ok {
		t.Fatal("测试准备：auto 槽位应空闲")
	}
	j := &Job{Kind: "auto"}
	j.addSlotLease(lease)
	j.HoldsAutoSlot.Store(true)
	j.HoldsScanSlot.Store(true)
	j.ReleaseQueuedSlots()
	if AutoJobBusy.Held() || ScanJobBusy.Load() {
		t.Fatalf("持有槽位的任务取消后应释放两个槽位")
	}
	other := &Job{Kind: "fix"}
	AutoJobBusy.Store(false)
	ScanJobBusy.Store(false)
	other.ReleaseQueuedSlots()
	if AutoJobBusy.Held() || ScanJobBusy.Load() {
		t.Fatalf("非扫描/自动任务不应意外占用槽位")
	}
}
