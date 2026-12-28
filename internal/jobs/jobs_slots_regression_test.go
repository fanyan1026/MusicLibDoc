package jobs

import "testing"

// 无损检测必须先抢到扫描槽位；扫描/整理占着槽位时应拒绝启动，且不能把槽位改掉。
func TestStartLosslessRefusesWhenScanBusy(t *testing.T) {
	ScanJobBusy.Store(true)
	t.Cleanup(func() {
		ScanJobBusy.Store(false)
		losslessSlot.Revoke()
	})
	if j := Default.StartLossless(true, 0); j != nil {
		t.Fatalf("扫描槽位被占用时不应启动无损检测：%v", j)
	}
	if !ScanJobBusy.Load() {
		t.Fatal("拒绝启动时不应改动 ScanJobBusy")
	}
	if losslessSlot.Held() {
		t.Fatal("拒绝启动时不应留下 lossless 槽位占用")
	}
}

// 旧任务迟到收尾不能清掉新任务刚获得的 lossless 槽位（命名 Lease fencing）。
func TestLosslessSlotLateReleaseDoesNotClearNewHolder(t *testing.T) {
	oldLease, ok := losslessSlot.TryAcquire("old-job")
	if !ok {
		t.Fatal("测试准备：lossless 槽位应可占用")
	}
	t.Cleanup(func() { losslessSlot.Revoke() })
	oldJob := &Job{}
	oldJob.HoldsLosslessSlot.Store(true)
	oldJob.setLosslessLease(oldLease)
	// 模拟租约回收后新任务接管槽位。
	losslessSlot.Revoke()
	newLease, ok := losslessSlot.TryAcquire("new-job")
	if !ok {
		t.Fatal("Revoke 后新任务应能占用槽位")
	}
	defer newLease.Release()
	oldJob.ReleaseQueuedSlots()
	if !losslessSlot.Held() {
		t.Fatal("旧任务迟到 ReleaseQueuedSlots 不应清掉新任务的 lossless 槽位")
	}
}

// 立即报错的占位修复任务不能持有修复/扫描槽位，否则收尾会释放别人的槽位。
func TestNewBlockedFixJobHoldsNoSlots(t *testing.T) {
	j := newBlockedFixJobFor(Default)
	if j.HoldsFixSlot.Load() || j.HoldsScanSlot.Load() {
		t.Fatalf("占位任务不应持槽位：fix=%v scan=%v", j.HoldsFixSlot.Load(), j.HoldsScanSlot.Load())
	}
}
