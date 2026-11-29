package main

import "testing"

func TestDropQueuedRemovesCancelledQueueEntry(t *testing.T) {
	m := &jobManager{jobs: map[string]*Job{}, running: map[string]*Job{}}
	a := &Job{ID: "a", Status: "queued"}
	b := &Job{ID: "b", Status: "queued"}
	m.jobs["a"] = a
	m.jobs["b"] = b
	m.queue = []*Job{a, b}
	m.dropQueued("a")
	if len(m.queue) != 1 || m.queue[0].ID != "b" {
		t.Fatalf("取消的排队任务必须移出队列：%v", m.queue)
	}
}

func TestReleaseQueuedSlotsOnlyReleasesOwnSlots(t *testing.T) {
	scanJobBusy.Store(false)
	autoJobBusy.Store(false)
	j := &Job{Kind: "auto"}
	j.holdsAutoSlot.Store(true)
	j.holdsScanSlot.Store(true)
	j.releaseQueuedSlots()
	if autoJobBusy.Load() || scanJobBusy.Load() {
		t.Fatalf("持有槽位的任务取消后应释放两个槽位")
	}
	other := &Job{Kind: "fix"}
	autoJobBusy.Store(false)
	scanJobBusy.Store(false)
	other.releaseQueuedSlots()
	if autoJobBusy.Load() || scanJobBusy.Load() {
		t.Fatalf("非扫描/自动任务不应意外占用槽位")
	}
}
