package jobs

import "testing"

// 重建靠 StartScanWithHook 的顺序：先确认扫描槽位到手，再清账本/作废旧结论。
// 槽位被扫描、整理、全自动、cue 任一方占着时，hook 一律不得执行，否则账本
// 被清空、任务却没起来，「最近入库」直接变空白。
func TestStartScanWithHookSkippedWhenSlotBusy(t *testing.T) {
	old := ScanJobBusy.Load()
	ScanJobBusy.Store(true)
	t.Cleanup(func() { ScanJobBusy.Store(old) })

	called := false
	j := StartScanWithHook(nil, false, "测试扫描", "std", func() { called = true })
	if j != nil {
		t.Fatalf("扫描槽位已占用时应返回 nil，got=%v", j)
	}
	if called {
		t.Fatal("抢不到扫描槽位时 hook 不得执行")
	}
}
