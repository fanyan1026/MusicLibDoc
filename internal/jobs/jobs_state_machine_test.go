package jobs

import (
	"testing"
	"time"
)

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

// 卡死任务标记 cancelling 后，宽限期内仍持有 lease；到期后必须自动回收槽位，
// 否则原 goroutine 永久阻塞在 SMB/NFS IO 时扫描/整理/自动入库会一直 409。
func TestStuckJobLeaseExpiresAndFencesLateRelease(t *testing.T) {
	oldBusy := ScanJobBusy.Load()
	ScanJobBusy.Store(false)
	resetScanSlotLeaseForTest()
	t.Cleanup(func() {
		resetScanSlotLeaseForTest()
		ScanJobBusy.Store(oldBusy)
	})

	j := &Job{ID: "stuck-scan", Status: string(JobRunning)}
	j.HoldsScanSlot.Store(true)
	j.claimScanSlotLease()
	ScanJobBusy.Store(true)
	if !j.scanSlotLeaseValid() {
		t.Fatal("刚 claim 的 lease 应有效")
	}
	now := time.Now()
	Default.markZombie(j, "卡死")
	if j.GetStatus() != string(JobCancelling) || !j.Cancelled() {
		t.Fatalf("卡死任务应标 cancelling 并取消：status=%s cancel=%v", j.GetStatus(), j.Cancelled())
	}
	if !j.scanSlotLeaseValid() {
		t.Fatal("宽限期内 lease 仍应有效，允许原 worker 及时收尾")
	}

	// 模拟宽限期结束：租约清理应回收槽位并允许新持有者接管。
	scanSlotLease.mu.Lock()
	if scanSlotLease.expires.After(now.Add(scanSlotStuckGrace + time.Second)) {
		scanSlotLease.mu.Unlock()
		t.Fatal("markZombie 应把租约缩短到宽限期")
	}
	scanSlotLease.expires = now.Add(-time.Second)
	scanSlotLease.mu.Unlock()
	expireScanSlotLeases(time.Now())
	if ScanJobBusy.Load() {
		t.Fatal("租约到期后应回收 ScanJobBusy，让新任务能获得槽位")
	}
	if j.scanSlotLeaseValid() {
		t.Fatal("租约被回收后旧任务 lease 必须失效")
	}

	nextToken, ok := ClaimScanSlot("next-scan")
	if !ok || nextToken == 0 {
		t.Fatal("回收后新持有者应能获取槽位")
	}
	if !ScanSlotLeaseValid("next-scan", nextToken) {
		t.Fatal("新持有者 lease 应有效")
	}
	// 原 goroutine 迟到收尾：旧 token 不得清掉新任务的槽位。
	j.ReleaseQueuedSlots()
	if !ScanJobBusy.Load() || !ScanSlotLeaseValid("next-scan", nextToken) {
		t.Fatal("旧任务迟到释放清掉了新持有者的槽位")
	}
	ReleaseScanSlot("next-scan", nextToken)
	if ScanJobBusy.Load() {
		t.Fatal("新持有者正常释放后槽位应空闲")
	}
}

// 租约到期除了 ScanJobBusy，还要回收 Fix/Download/Cue/Lossless/Auto 的独占槽位；
// 旧 worker 迟到释放不能清掉新持有者的辅助槽位。
func TestExpiredFixLeaseClearsAuxSlotAndFencesLateRelease(t *testing.T) {
	oldScan := ScanJobBusy.Load()
	oldFix := FixJobBusy.Load()
	ScanJobBusy.Store(true)
	resetScanSlotLeaseForTest()
	t.Cleanup(func() {
		resetScanSlotLeaseForTest()
		ScanJobBusy.Store(oldScan)
		FixJobBusy.Store(oldFix)
	})

	oldFixLease, ok := FixJobBusy.TryAcquire("stuck-fix")
	if !ok {
		t.Fatal("测试准备：fix 槽位应可占用")
	}
	old := &Job{ID: "stuck-fix", Status: string(JobRunning)}
	old.addSlotLease(oldFixLease)
	old.HoldsScanSlot.Store(true)
	old.HoldsFixSlot.Store(true)
	old.claimScanSlotLease()
	if old.scanSlotLeaseToken() == 0 {
		t.Fatal("fix 任务应登记扫描租约")
	}
	scanSlotLease.mu.Lock()
	scanSlotLease.expires = time.Now().Add(-time.Second)
	scanSlotLease.mu.Unlock()
	expireScanSlotLeases(time.Now())
	if ScanJobBusy.Load() || FixJobBusy.Load() {
		t.Fatalf("租约到期应回收扫描与修复槽位：scan=%v fix=%v", ScanJobBusy.Load(), FixJobBusy.Load())
	}
	if old.GetStatus() != string(JobError) {
		t.Fatalf("租约过期后卡死任务应落 error 终态，实际 %s", old.GetStatus())
	}

	// 新修复任务接管后，旧 worker 迟到释放不得清掉新持有者的槽位。
	ScanJobBusy.Store(true)
	nextFixLease, ok := FixJobBusy.TryAcquire("next-fix")
	if !ok {
		t.Fatal("测试准备：新修复任务应能占用 fix 槽位")
	}
	next := &Job{ID: "next-fix", Status: string(JobRunning)}
	next.addSlotLease(nextFixLease)
	next.HoldsScanSlot.Store(true)
	next.HoldsFixSlot.Store(true)
	next.claimScanSlotLease()
	old.ReleaseQueuedSlots()
	if !ScanJobBusy.Load() || !FixJobBusy.Load() {
		t.Fatal("旧修复任务迟到释放清掉了新持有者的槽位")
	}
	next.ReleaseQueuedSlots()
	if ScanJobBusy.Load() || FixJobBusy.Load() {
		t.Fatal("新修复任务正常释放后槽位应空闲")
	}
}

// CUE 任务迟到收尾不能在 lease 失效时直接清掉新 CUE 任务的槽位。
func TestExpiredCueLeaseFencesLateCueRelease(t *testing.T) {
	oldScan := ScanJobBusy.Load()
	ScanJobBusy.Store(true)
	resetScanSlotLeaseForTest()
	t.Cleanup(func() {
		resetScanSlotLeaseForTest()
		ScanJobBusy.Store(oldScan)
		cueSlot.Revoke()
	})
	oldCueLease, ok := cueSlot.TryAcquire("stuck-cue")
	if !ok {
		t.Fatal("测试准备：cue 槽位应空闲")
	}

	old := &Job{ID: "stuck-cue", Status: string(JobRunning)}
	old.addSlotLease(oldCueLease)
	old.HoldsScanSlot.Store(true)
	old.HoldsCueSlot.Store(true)
	old.claimScanSlotLease()
	scanSlotLease.mu.Lock()
	scanSlotLease.expires = time.Now().Add(-time.Second)
	scanSlotLease.mu.Unlock()
	expireScanSlotLeases(time.Now())
	if ScanJobBusy.Load() || cueSlot.Held() {
		t.Fatal("租约到期应回收扫描与 CUE 槽位")
	}

	ScanJobBusy.Store(true)
	nextCueLease, ok := cueSlot.TryAcquire("next-cue")
	if !ok {
		t.Fatal("测试准备：新 CUE 任务应能占用 cue 槽位")
	}
	next := &Job{ID: "next-cue", Status: string(JobRunning)}
	next.addSlotLease(nextCueLease)
	next.HoldsScanSlot.Store(true)
	next.HoldsCueSlot.Store(true)
	next.claimScanSlotLease()
	old.ReleaseQueuedSlots()
	if !ScanJobBusy.Load() || !cueSlot.Held() {
		t.Fatal("旧 CUE 任务迟到释放清掉了新持有者的槽位")
	}
	next.ReleaseQueuedSlots()
	if ScanJobBusy.Load() || cueSlot.Held() {
		t.Fatal("新 CUE 任务正常释放后槽位应空闲")
	}
}

// 排队任务没有 Tick/Log 心跳：等待超过 45 分钟不能因租约到期被判失败。
func TestQueuedJobLeaseRenewsWhileWaiting(t *testing.T) {
	newTestManager(t)
	oldBusy := ScanJobBusy.Load()
	resetScanSlotLeaseForTest()
	t.Cleanup(func() {
		resetScanSlotLeaseForTest()
		ScanJobBusy.Store(oldBusy)
	})
	ScanJobBusy.Store(true)

	j := Default.NewJob("排队扫描", "scan")
	j.claimScanSlotLease()
	if j.scanSlotLeaseToken() == 0 {
		t.Fatal("排队任务应登记扫描租约")
	}
	Default.Queue = []*Job{j}
	scanSlotLease.mu.Lock()
	scanSlotLease.expires = time.Now().Add(-time.Second)
	scanSlotLease.mu.Unlock()

	expireScanSlotLeases(time.Now())
	if j.GetStatus() != string(JobQueued) {
		t.Fatalf("排队等待不应被判失败，实际状态 %q", j.GetStatus())
	}
	if !j.scanSlotLeaseValid() || !ScanJobBusy.Load() {
		t.Fatal("排队等待应续租且槽位保持占用")
	}
	if len(Default.Queue) != 1 || Default.Queue[0].ID != j.ID {
		t.Fatalf("排队任务不应被摘除：%#v", Default.Queue)
	}
}

// 状态还是 queued 但已经不在所属 Manager 队列里的孤儿任务不能无限续租。
func TestOrphanQueuedLeaseExpiresWhenMissingFromQueue(t *testing.T) {
	newTestManager(t)
	oldBusy := ScanJobBusy.Load()
	resetScanSlotLeaseForTest()
	t.Cleanup(func() {
		resetScanSlotLeaseForTest()
		ScanJobBusy.Store(oldBusy)
	})
	ScanJobBusy.Store(true)

	j := Default.NewJob("孤儿排队扫描", "scan")
	j.claimScanSlotLease()
	if len(Default.Queue) != 0 {
		t.Fatalf("测试应构造不在队列中的孤儿任务，实际队列 %#v", Default.Queue)
	}
	scanSlotLease.mu.Lock()
	scanSlotLease.expires = time.Now().Add(-time.Second)
	scanSlotLease.mu.Unlock()

	expireScanSlotLeases(time.Now())
	if j.GetStatus() != string(JobError) {
		t.Fatalf("孤儿 queued 任务租约到期应落 error，实际状态 %q", j.GetStatus())
	}
	if j.scanSlotLeaseValid() || ScanJobBusy.Load() {
		t.Fatal("孤儿 queued 任务不应续租，租约到期应释放扫描槽位")
	}
}

// 非 Default Manager 提交的任务按自己的 owner 队列续租，不能误查包级 Default。
func TestQueuedLeaseUsesOwnerManagerQueue(t *testing.T) {
	newTestManager(t)
	oldBusy := ScanJobBusy.Load()
	resetScanSlotLeaseForTest()
	t.Cleanup(func() {
		resetScanSlotLeaseForTest()
		ScanJobBusy.Store(oldBusy)
	})
	ScanJobBusy.Store(true)

	mgr := NewManager()
	j := mgr.NewJob("独立队列扫描", "scan")
	j.claimScanSlotLease()
	mgr.Queue = []*Job{j}
	scanSlotLease.mu.Lock()
	scanSlotLease.expires = time.Now().Add(-time.Second)
	scanSlotLease.mu.Unlock()

	expireScanSlotLeases(time.Now())
	if j.GetStatus() != string(JobQueued) || !j.scanSlotLeaseValid() {
		t.Fatalf("在所属 Manager 队列中的任务应续租，状态=%q 有效=%v", j.GetStatus(), j.scanSlotLeaseValid())
	}
}

// 排队任务异常被回收时，终态任务必须从 Queue 摘掉，不能虚增后续任务 queue_pos。
func TestExpiredQueuedLeaseDropsQueueEntry(t *testing.T) {
	newTestManager(t)
	oldBusy := ScanJobBusy.Load()
	resetScanSlotLeaseForTest()
	t.Cleanup(func() {
		resetScanSlotLeaseForTest()
		ScanJobBusy.Store(oldBusy)
	})
	ScanJobBusy.Store(true)

	j := Default.NewJob("等待扫描", "scan")
	j.mu.Lock()
	j.cancel = true // 模拟已请求取消但尚未出队的异常窗口，避免被排队续租救回
	j.mu.Unlock()
	j.claimScanSlotLease()
	next := Default.NewJob("后续扫描", "scan")
	Default.Queue = []*Job{j, next}
	scanSlotLease.mu.Lock()
	scanSlotLease.expires = time.Now().Add(-time.Second)
	scanSlotLease.mu.Unlock()

	expireScanSlotLeases(time.Now())
	if j.GetStatus() != string(JobCancelled) {
		t.Fatalf("已请求取消的排队任务租约到期应落 cancelled，实际 %q", j.GetStatus())
	}
	if len(Default.Queue) != 1 || Default.Queue[0].ID != next.ID {
		t.Fatalf("终态任务必须从队列摘除：%#v", Default.Queue)
	}
	if ScanJobBusy.Load() {
		t.Fatal("租约到期应释放扫描槽位")
	}
	_, queued := Default.List()
	if len(queued) != 1 || queued[0].ID != next.ID || queued[0].QueuePos == nil || *queued[0].QueuePos != 1 {
		t.Fatalf("后续任务 queue_pos 应从 1 开始：%#v", queued)
	}
}

// 排队等待超过上限应主动终止，即使租约本身还在续租窗口内也不能无限占位。
func TestQueuedLeaseTimesOutAfterMaxWait(t *testing.T) {
	newTestManager(t)
	oldBusy := ScanJobBusy.Load()
	resetScanSlotLeaseForTest()
	t.Cleanup(func() {
		resetScanSlotLeaseForTest()
		ScanJobBusy.Store(oldBusy)
	})
	ScanJobBusy.Store(true)

	j := Default.NewJob("等待扫描", "scan")
	j.claimScanSlotLease()
	next := Default.NewJob("后续扫描", "scan")
	Default.Queue = []*Job{j, next}
	now := time.Now()
	scanSlotLease.mu.Lock()
	scanSlotLease.queuedSince = now.Add(-3 * time.Hour)
	scanSlotLease.expires = now.Add(time.Hour)
	scanSlotLease.mu.Unlock()

	expireScanSlotLeases(now)
	if j.GetStatus() != string(JobError) {
		t.Fatalf("排队超时应落 error，实际 %q", j.GetStatus())
	}
	if len(Default.Queue) != 1 || Default.Queue[0].ID != next.ID {
		t.Fatalf("超时任务必须从队列摘除：%#v", Default.Queue)
	}
	if ScanJobBusy.Load() {
		t.Fatal("排队超时应释放扫描槽位")
	}
}

// 运行中已请求取消的任务，租约到期收尾必须记为 cancelled 而不是 error。
func TestCancellingLeaseExpiresAsCancelled(t *testing.T) {
	newTestManager(t)
	oldBusy := ScanJobBusy.Load()
	resetScanSlotLeaseForTest()
	t.Cleanup(func() {
		resetScanSlotLeaseForTest()
		ScanJobBusy.Store(oldBusy)
	})
	ScanJobBusy.Store(true)

	j := Default.NewJob("运行中任务", "scan")
	j.SetStatus("running")
	j.claimScanSlotLease()
	j.mu.Lock()
	j.cancel = true
	j.transitionLocked(JobCancelling, "cancel_running")
	j.mu.Unlock()
	scanSlotLease.mu.Lock()
	scanSlotLease.expires = time.Now().Add(-time.Second)
	scanSlotLease.mu.Unlock()

	expireScanSlotLeases(time.Now())
	if j.GetStatus() != string(JobCancelled) {
		t.Fatalf("取消中任务租约到期应落 cancelled，实际 %q", j.GetStatus())
	}
	if ScanJobBusy.Load() {
		t.Fatal("租约到期应释放扫描槽位")
	}
}

// 运行中卡死任务的租约到期后必须走完整 finish：否则任务永久留在 Running，
// 并行槽位泄漏，max_parallel=1 时排队任务永远不会被调度。
func TestExpiredRunningLeaseFinishesJobAndSchedulesNext(t *testing.T) {
	newTestManager(t)
	oldBusy := ScanJobBusy.Load()
	ScanJobBusy.Store(false)
	resetScanSlotLeaseForTest()
	t.Cleanup(func() {
		resetScanSlotLeaseForTest()
		ScanJobBusy.Store(oldBusy)
	})

	j := Default.NewJob("卡死扫描", "scan")
	j.SetStatus(string(JobRunning))
	j.claimScanSlotLease()
	ScanJobBusy.Store(true)
	Default.mu.Lock()
	Default.Running[j.ID] = j
	Default.mu.Unlock()

	ran := make(chan struct{})
	next := Default.NewJob("后续扫描", "scan")
	next.setRun(func(next *Job) {
		close(ran)
		next.SetStatus(string(JobDone))
	})
	Default.mu.Lock()
	Default.Queue = []*Job{next}
	Default.mu.Unlock()

	scanSlotLease.mu.Lock()
	scanSlotLease.expires = time.Now().Add(-time.Second)
	scanSlotLease.mu.Unlock()
	expireScanSlotLeases(time.Now())

	if j.GetStatus() != string(JobError) {
		t.Fatalf("租约过期任务应落 error 终态，实际 %q", j.GetStatus())
	}
	if !j.finished.Load() || !j.slotsReleased.Load() {
		t.Fatalf("租约过期任务应完成 finish 收尾：finished=%v slotsReleased=%v", j.finished.Load(), j.slotsReleased.Load())
	}
	select {
	case <-j.finishCh:
	default:
		t.Fatal("租约过期任务应关闭 finishCh，通知看门狗退出")
	}
	Default.mu.Lock()
	_, stillRunning := Default.Running[j.ID]
	queued := len(Default.Queue)
	Default.mu.Unlock()
	if stillRunning {
		t.Fatal("租约过期收尾后任务不应继续留在 Manager.Running 中")
	}
	if queued != 0 {
		t.Fatalf("finish 应认领队列中的下一个任务，当前 Queue=%#v", Default.Queue)
	}
	select {
	case <-ran:
	case <-time.After(2 * time.Second):
		t.Fatal("运行槽位释放后，排队任务应被调度执行")
	}
	select {
	case <-next.finishCh:
	case <-time.After(2 * time.Second):
		t.Fatal("后续任务应完成收尾")
	}
}

// List 不能在持有 Manager 锁时逐个拿 Job 锁做快照，否则慢任务会阻塞入队/取消。
func TestManagerListDoesNotHoldManagerLockWhileSnapshotting(t *testing.T) {
	newTestManager(t)
	j := Default.NewJob("运行中", "scan")
	j.SetStatus("running")
	j.mu.Lock()
	done := make(chan struct{})
	go func() {
		_, _ = Default.List()
		close(done)
	}()
	time.Sleep(30 * time.Millisecond)
	lockOK := make(chan struct{})
	probe := 0
	go func() {
		Default.mu.Lock()
		probe++
		Default.mu.Unlock()
		if probe == 1 {
			close(lockOK)
		}
	}()
	select {
	case <-lockOK:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("List 持有 Manager 锁等待 Job 锁，阻塞了其他队列操作")
	}
	j.mu.Unlock()
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("释放 Job 锁后 List 应完成")
	}
}

// 非任务路径（封面 GC）同样走带 TTL 的 lease：过期能回收，旧 token 不能
// 续租或清掉后来者。
func TestCoverGCLeaseLifecycle(t *testing.T) {
	oldBusy := ScanJobBusy.Load()
	ScanJobBusy.Store(false)
	resetScanSlotLeaseForTest()
	t.Cleanup(func() {
		resetScanSlotLeaseForTest()
		ScanJobBusy.Store(oldBusy)
	})

	token, ok := ClaimScanSlot("cover-gc")
	if !ok || token == 0 {
		t.Fatal("空闲时应能获取封面 GC lease")
	}
	if _, ok := ClaimScanSlot("other"); ok {
		t.Fatal("已有持有者时不能重复获取")
	}
	if !RenewScanSlot("cover-gc", token) {
		t.Fatal("有效 token 应能续租")
	}
	scanSlotLease.mu.Lock()
	scanSlotLease.expires = time.Now().Add(-time.Second)
	scanSlotLease.mu.Unlock()
	if RenewScanSlot("cover-gc", token) {
		t.Fatal("已过期的 lease 不能靠迟到续租复活")
	}
	expireScanSlotLeases(time.Now())
	if ScanJobBusy.Load() || ScanSlotLeaseValid("cover-gc", token) {
		t.Fatal("过期 lease 应被回收并失效")
	}
	if RenewScanSlot("cover-gc", token) {
		t.Fatal("回收后的旧 token 不能续租")
	}
	next, ok := ClaimScanSlot("next")
	if !ok {
		t.Fatal("回收后应能重新获取槽位")
	}
	ReleaseScanSlot("cover-gc", token)
	if !ScanJobBusy.Load() || !ScanSlotLeaseValid("next", next) {
		t.Fatal("旧持有者释放不应影响新持有者")
	}
	ReleaseScanSlot("next", next)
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
