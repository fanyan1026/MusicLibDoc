package jobs

import "testing"

func TestJobStateMachineNormalFlow(t *testing.T) {
	j := &Job{Status: string(JobQueued)}
	if !j.claimRunning() {
		t.Fatal("queued 任务应能认领为 running")
	}
	if j.State() != JobRunning {
		t.Fatalf("认领后状态=%s", j.State())
	}
	j.SetStatus(string(JobCancelling))
	if !j.transitionLocked(JobDone, "test_done") {
		t.Fatal("cancelling 任务完成时应落 done")
	}
}

func TestJobStateMachineRejectsLateTerminalOverwrite(t *testing.T) {
	j := &Job{Status: string(JobRunning)}
	j.SetStatus(string(JobCancelled))
	epoch := j.StateEpoch()
	j.SetStatus(string(JobDone))
	if j.State() != JobCancelled {
		t.Fatalf("已取消任务不能被迟到的 done 覆盖：%s", j.State())
	}
	if j.StateEpoch() != epoch {
		t.Fatalf("被拒绝的迁移不应递增 epoch：%d -> %d", epoch, j.StateEpoch())
	}
}

func TestJobStateMachineQueuedCancelThenClaimFails(t *testing.T) {
	j := &Job{Status: string(JobQueued)}
	if !j.transitionLocked(JobCancelled, "cancel_queued") {
		t.Fatal("queued -> cancelled 应合法")
	}
	if j.claimRunning() {
		t.Fatal("已取消的排队任务不能复活成 running")
	}
	if j.State() != JobCancelled {
		t.Fatalf("状态被复活：%s", j.State())
	}
}

func TestScanSlotLeaseFencesStaleRelease(t *testing.T) {
	oldBusy := ScanJobBusy.Load()
	ScanJobBusy.Store(false)
	resetScanSlotLeaseForTest()
	t.Cleanup(func() {
		resetScanSlotLeaseForTest()
		ScanJobBusy.Store(oldBusy)
	})

	old := &Job{ID: "old-scan"}
	old.HoldsScanSlot.Store(true)
	old.claimScanSlotLease()
	next := &Job{ID: "new-scan"}
	next.HoldsScanSlot.Store(true)
	next.claimScanSlotLease()
	ScanJobBusy.Store(true)

	// 旧任务的迟到释放没有资格清掉新任务刚占的槽位。
	old.ReleaseQueuedSlots()
	if !ScanJobBusy.Load() {
		t.Fatal("旧 lease 不应释放新任务的扫描槽位")
	}
	next.ReleaseQueuedSlots()
	if ScanJobBusy.Load() {
		t.Fatal("当前 lease 应能释放自己的扫描槽位")
	}
}

func TestLegacyJobReleaseDoesNotClearClaimedLease(t *testing.T) {
	oldBusy := ScanJobBusy.Load()
	ScanJobBusy.Store(false)
	resetScanSlotLeaseForTest()
	t.Cleanup(func() {
		resetScanSlotLeaseForTest()
		ScanJobBusy.Store(oldBusy)
	})

	next := &Job{ID: "claimed-scan"}
	next.HoldsScanSlot.Store(true)
	next.claimScanSlotLease()
	ScanJobBusy.Store(true)

	legacy := &Job{ID: "legacy-scan"}
	legacy.HoldsScanSlot.Store(true)
	legacy.ReleaseQueuedSlots()
	if !ScanJobBusy.Load() {
		t.Fatal("未 claim 的旧任务也不应清掉已 claim 的新任务槽位")
	}
	next.ReleaseQueuedSlots()
}
