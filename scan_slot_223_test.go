package main

import "testing"

func TestStartScanRefusesWhenSlotIsBusy(t *testing.T) {
	old := scanJobBusy.Load()
	scanJobBusy.Store(true)
	t.Cleanup(func() { scanJobBusy.Store(old) })

	if j := startScan(nil, false, "测试扫描", "std"); j != nil {
		t.Fatalf("扫描槽位已占用时 startScan 应返回 nil，got=%v", j)
	}
}

func TestQueuedScanCancelReleasesSlot(t *testing.T) {
	old := scanJobBusy.Load()
	scanJobBusy.Store(true)
	t.Cleanup(func() { scanJobBusy.Store(old) })

	j := &Job{Kind: "scan", Status: "queued"}
	if !j.RequestCancel() {
		t.Fatal("queued scan should accept cancel")
	}
	if scanJobBusy.Load() {
		t.Fatal("取消排队中的扫描后必须释放扫描槽位")
	}
}
