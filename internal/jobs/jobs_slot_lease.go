package jobs

import "sync"

// scanSlotLease 是共享扫描槽位的 owner 账本。ScanJobBusy 只表达“有没有人占”，
// 这个 token 表达“是谁占的”：旧任务迟到的 ReleaseQueuedSlots 不能清掉新任务
// 刚抢到的槽位（典型场景：取消/超时后收尾 goroutine 晚到）。
//
// 只有显式 claim 的 job 参与 fencing；测试/旧路径手工构造的 Job token 为 0，
// 保持原来的释放语义，避免为了 fencing 改坏大量夹具。
type scanSlotLeaseState struct {
	mu    sync.Mutex
	jobID string
	token uint64
	seq   uint64
}

var scanSlotLease scanSlotLeaseState

func (j *Job) claimScanSlotLease() {
	if j == nil {
		return
	}
	j.mu.Lock()
	released := j.slotsReleased.Load() || JobState(j.Status).terminal()
	j.mu.Unlock()
	if released {
		return
	}
	scanSlotLease.mu.Lock()
	scanSlotLease.seq++
	token := scanSlotLease.seq
	scanSlotLease.jobID, scanSlotLease.token = j.ID, token
	scanSlotLease.mu.Unlock()

	j.mu.Lock()
	j.scanLease = token
	j.mu.Unlock()
	// 取消可能刚好发生在登记之后：把刚写进去的 owner 收回，避免旧任务
	// 覆盖新任务已抢到的 lease。
	if j.slotsReleased.Load() {
		j.mu.Lock()
		j.scanLease = 0
		j.mu.Unlock()
		scanSlotLease.mu.Lock()
		if scanSlotLease.token == token {
			scanSlotLease.jobID, scanSlotLease.token = "", 0
		}
		scanSlotLease.mu.Unlock()
	}
}

// releaseScanSlotLease 返回 true 表示调用者有权清掉 ScanJobBusy。
func (j *Job) releaseScanSlotLease() bool {
	if j == nil {
		return true
	}
	j.mu.Lock()
	token := j.scanLease
	j.mu.Unlock()
	if token == 0 {
		// 未 claim 的旧路径：如果没有别的 job 正持有 registry，就允许释放；
		// 否则这段迟到收尾仍可能清掉新任务的槽位。
		scanSlotLease.mu.Lock()
		if scanSlotLease.token != 0 && scanSlotLease.jobID != j.ID {
			scanSlotLease.mu.Unlock()
			return false
		}
		scanSlotLease.jobID, scanSlotLease.token = "", 0
		scanSlotLease.mu.Unlock()
		return true
	}
	scanSlotLease.mu.Lock()
	defer scanSlotLease.mu.Unlock()
	if scanSlotLease.token != 0 && scanSlotLease.token != token {
		return false
	}
	scanSlotLease.jobID, scanSlotLease.token = "", 0
	j.mu.Lock()
	j.scanLease = 0
	j.mu.Unlock()
	return true
}

func resetScanSlotLeaseForTest() {
	scanSlotLease.mu.Lock()
	scanSlotLease.jobID, scanSlotLease.token = "", 0
	scanSlotLease.mu.Unlock()
}
