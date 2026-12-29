package jobs

import "testing"

func TestDropQueuedRemovesCancelledQueueEntry(t *testing.T) {
	m := &Manager{Jobs: map[string]*Job{}, Running: map[string]*Job{}}
	a := &Job{JobState: jobState{Status: "queued"}, ID: "a"}
	b := &Job{JobState: jobState{Status: "queued"}, ID: "b"}
	m.Jobs["a"] = a
	m.Jobs["b"] = b
	resetQueue(m, a, b)
	m.DropQueued("a")
	items := queueItems(m)
	if len(items) != 1 || items[0].ID != "b" {
		t.Fatalf("取消的排队任务必须移出队列：%v", items)
	}
}

func TestReleaseQueuedSlotsOnlyReleasesOwnSlots(t *testing.T) {
	resetScanSlotLeaseForTest()
	lease, ok := AutoJobBusy.TryAcquire("auto")
	if !ok {
		t.Fatal("测试准备：auto 槽位应空闲")
	}
	j := &Job{Kind: "auto"}
	j.addSlotLease(lease)
	j.scanSlotHeld = true
	j.ReleaseQueuedSlots()
	if AutoJobBusy.Held() || ScanSlotHeld() {
		t.Fatalf("持有槽位的任务取消后应释放两个槽位")
	}
	other := &Job{Kind: "fix"}
	AutoJobBusy.Revoke()
	resetScanSlotLeaseForTest()
	other.ReleaseQueuedSlots()
	if AutoJobBusy.Held() || ScanSlotHeld() {
		t.Fatalf("非扫描/自动任务不应意外占用槽位")
	}
}
