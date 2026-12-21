package jobs

import "testing"

// 无损检测必须先抢到扫描槽位；扫描/整理占着槽位时应拒绝启动，且不能把槽位改掉。
func TestStartLosslessRefusesWhenScanBusy(t *testing.T) {
	ScanJobBusy.Store(true)
	t.Cleanup(func() {
		ScanJobBusy.Store(false)
		losslessJobRunning.Store(false)
	})
	if j := Default.StartLossless(true, 0); j != nil {
		t.Fatalf("扫描槽位被占用时不应启动无损检测：%v", j)
	}
	if !ScanJobBusy.Load() {
		t.Fatal("拒绝启动时不应改动 ScanJobBusy")
	}
	if losslessJobRunning.Load() {
		t.Fatal("拒绝启动时不应留下 losslessJobRunning")
	}
}

// 立即报错的占位修复任务不能持有修复/扫描槽位，否则收尾会释放别人的槽位。
func TestNewBlockedFixJobHoldsNoSlots(t *testing.T) {
	j := newBlockedFixJobFor(Default)
	if j.HoldsFixSlot.Load() || j.HoldsScanSlot.Load() {
		t.Fatalf("占位任务不应持槽位：fix=%v scan=%v", j.HoldsFixSlot.Load(), j.HoldsScanSlot.Load())
	}
}
