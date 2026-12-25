package jobs

import (
	"sync"
	"time"
)

// scanSlotLease 是共享扫描槽位的 owner 账本。ScanJobBusy 只表达“有没有人占”，
// 这个 token 表达“是谁占的”：旧任务迟到的 ReleaseQueuedSlots 不能清掉新任务
// 刚抢到的槽位（典型场景：取消/超时后收尾 goroutine 晚到）。
//
// 租约有 TTL：正常任务通过任务心跳续租；看门狗判定卡死后把租约缩短到一个短暂
// 宽限期，到期仍无心跳就撤销 lease 并清掉 ScanJobBusy，让后续扫描/整理可以恢复。
// 原 worker 仍持有旧 token，所有释放/提交写入口都必须校验 lease 仍然有效，迟到
// 的释放既清不掉新持有者，旧 worker 也不能再提交曲库/覆盖新任务结果。
//
// 只有显式 claim 的 job 参与 fencing；测试/旧路径手工构造的 Job token 为 0，
// 保持原来的释放语义，避免为了 fencing 改坏大量夹具。
type scanSlotLeaseState struct {
	mu      sync.Mutex
	jobID   string
	token   uint64
	seq     uint64
	expires time.Time
}

var (
	scanSlotLease       scanSlotLeaseState
	scanSlotLeaseTTL    = 45 * time.Minute
	scanSlotStuckGrace  = 2 * time.Minute
	scanSlotJanitorOnce sync.Once
	scanSlotSweepEvery  = 30 * time.Second
	scanSlotNowForTest  func() time.Time
)

func scanSlotNow() time.Time {
	if scanSlotNowForTest != nil {
		return scanSlotNowForTest()
	}
	return time.Now()
}

func ensureScanSlotJanitor() {
	scanSlotJanitorOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(scanSlotSweepEvery)
			defer ticker.Stop()
			for range ticker.C {
				expireScanSlotLeases(scanSlotNow())
			}
		}()
	})
}

func (j *Job) scanSlotLeaseToken() uint64 {
	if j == nil {
		return 0
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.scanLease
}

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
	token := claimScanSlotLeaseOwner(j.ID)
	j.mu.Lock()
	j.scanLease = token
	released = j.slotsReleased.Load()
	j.mu.Unlock()
	// 取消可能刚好发生在登记之后：把刚写进去的 owner 收回，避免旧任务
	// 覆盖新任务已抢到的 lease。
	if released {
		j.mu.Lock()
		j.scanLease = 0
		j.mu.Unlock()
		releaseScanSlotLeaseOwner(j.ID, token)
	}
}

// claimScanSlotLeaseOwner 为已通过 ScanJobBusy CAS 的持有者（例如自动入库轮询）
// 登记带 TTL 的 fencing owner。调用方负责在释放成功时清 ScanJobBusy。
func claimScanSlotLeaseOwner(owner string) uint64 {
	ensureScanSlotJanitor()
	now := scanSlotNow()
	scanSlotLease.mu.Lock()
	defer scanSlotLease.mu.Unlock()
	scanSlotLease.seq++
	token := scanSlotLease.seq
	scanSlotLease.jobID, scanSlotLease.token = owner, token
	scanSlotLease.expires = now.Add(scanSlotLeaseTTL)
	return token
}

// renewScanSlotLeaseOwner 续租；owner/token 不匹配（已被撤销或被新持有者接管）
// 返回 false，调用方应尽快停止后续写操作。
func renewScanSlotLeaseOwner(owner string, token uint64) bool {
	if token == 0 {
		return false
	}
	now := scanSlotNow()
	scanSlotLease.mu.Lock()
	defer scanSlotLease.mu.Unlock()
	if scanSlotLease.token != token || scanSlotLease.jobID != owner {
		return false
	}
	// 已被 TTL 判定过期的租约不能靠迟到的续租复活；等清理器回收并由新持有者接管。
	if !scanSlotLease.expires.IsZero() && !now.Before(scanSlotLease.expires) {
		return false
	}
	scanSlotLease.expires = now.Add(scanSlotLeaseTTL)
	return true
}

// shortenScanSlotLeaseOwner 在 watchdog 判定卡死后把租约截止时间提前到宽限期，
// 给仍能及时收尾的 worker 留出释放窗口；仍未退出则到期后回收槽位。
func shortenScanSlotLeaseOwner(owner string, token uint64, deadline time.Time) {
	if token == 0 {
		return
	}
	scanSlotLease.mu.Lock()
	defer scanSlotLease.mu.Unlock()
	if scanSlotLease.token != token || scanSlotLease.jobID != owner {
		return
	}
	if scanSlotLease.expires.IsZero() || deadline.Before(scanSlotLease.expires) {
		scanSlotLease.expires = deadline
	}
}

func scanSlotLeaseOwnerValid(owner string, token uint64) bool {
	if token == 0 {
		return false
	}
	now := scanSlotNow()
	scanSlotLease.mu.Lock()
	defer scanSlotLease.mu.Unlock()
	if scanSlotLease.token != token || scanSlotLease.jobID != owner {
		return false
	}
	if !scanSlotLease.expires.IsZero() && !now.Before(scanSlotLease.expires) {
		return false
	}
	return true
}

// releaseScanSlotLeaseOwner 仅在 registry 仍属于该 owner/token 时释放；
// 返回 false 表示槽位已被新持有者接管或租约已被撤销，调用方不能清 ScanJobBusy。
func releaseScanSlotLeaseOwner(owner string, token uint64) bool {
	if token == 0 {
		return false
	}
	scanSlotLease.mu.Lock()
	defer scanSlotLease.mu.Unlock()
	if scanSlotLease.token != token || scanSlotLease.jobID != owner {
		return false
	}
	scanSlotLease.jobID, scanSlotLease.token = "", 0
	scanSlotLease.expires = time.Time{}
	return true
}

// expireScanSlotLeases 回收已经超过 TTL 的 lease。调用方持有本包锁外的任何
// 业务锁都无影响；清理 registry 与清 ScanJobBusy 在同一把 lease 锁内完成，
// 新持有者只有等 ScanJobBusy 变 false 后才能 CAS 进来登记新 token，不会出现
// 「旧清理代码清掉新持有者槽位」的窗口。
func expireScanSlotLeases(now time.Time) {
	scanSlotLease.mu.Lock()
	defer scanSlotLease.mu.Unlock()
	if scanSlotLease.token == 0 || scanSlotLease.expires.IsZero() || now.Before(scanSlotLease.expires) {
		return
	}
	scanSlotLease.jobID, scanSlotLease.token = "", 0
	scanSlotLease.expires = time.Time{}
	ScanJobBusy.Store(false)
}

// releaseScanSlotLease 返回 true 表示调用者有权清掉 ScanJobBusy。
func (j *Job) releaseScanSlotLease() bool {
	if j == nil {
		return true
	}
	token := j.scanSlotLeaseToken()
	if token == 0 {
		// 未 claim 的旧路径：如果没有别的 job 正持有 registry，就允许释放；
		// 否则这段迟到收尾仍可能清掉新任务的槽位。
		scanSlotLease.mu.Lock()
		if scanSlotLease.token != 0 && scanSlotLease.jobID != j.ID {
			scanSlotLease.mu.Unlock()
			return false
		}
		scanSlotLease.jobID, scanSlotLease.token = "", 0
		scanSlotLease.expires = time.Time{}
		scanSlotLease.mu.Unlock()
		return true
	}
	scanSlotLease.mu.Lock()
	if scanSlotLease.token != token || scanSlotLease.jobID != j.ID {
		scanSlotLease.mu.Unlock()
		return false
	}
	scanSlotLease.jobID, scanSlotLease.token = "", 0
	scanSlotLease.expires = time.Time{}
	scanSlotLease.mu.Unlock()
	j.mu.Lock()
	if j.scanLease == token {
		j.scanLease = 0
	}
	j.mu.Unlock()
	return true
}

// scanSlotLeaseValid 判断任务持有的扫描槽位 lease 是否仍然有效。token=0 的
// 旧夹具/手工构造 Job 不受影响，保持 true；真正 claim 过的任务在租约被撤销后
// 返回 false，写库/落位前必须检查并放弃继续操作。
func (j *Job) scanSlotLeaseValid() bool {
	if j == nil {
		return true
	}
	token := j.scanSlotLeaseToken()
	if token == 0 {
		return true
	}
	return scanSlotLeaseOwnerValid(j.ID, token)
}

// renewScanSlotLease 给本任务持有的 lease 续租；已取消/已收尾的任务不再续租。
func (j *Job) renewScanSlotLease() {
	if j == nil {
		return
	}
	j.mu.Lock()
	token := j.scanLease
	status := JobState(j.Status)
	expired := j.cancel || status.terminal() || status == JobCancelling
	j.mu.Unlock()
	if token == 0 || expired {
		return
	}
	renewScanSlotLeaseOwner(j.ID, token)
}

// ClaimScanSlot 是给非任务路径（如封面缓存 GC）使用的统一槽位获取入口：
// CAS 占位并登记带 TTL 的 lease，失败返回 false。
func ClaimScanSlot(owner string) (uint64, bool) {
	if !ScanJobBusy.CompareAndSwap(false, true) {
		return 0, false
	}
	return claimScanSlotLeaseOwner(owner), true
}

// ReleaseScanSlot 只在 owner/token 仍有效时释放槽位，迟到释放不会清掉新持有者。
func ReleaseScanSlot(owner string, token uint64) {
	if releaseScanSlotLeaseOwner(owner, token) {
		ScanJobBusy.Store(false)
	}
}

// RenewScanSlot 给非任务持有者续租。
func RenewScanSlot(owner string, token uint64) bool {
	return renewScanSlotLeaseOwner(owner, token)
}

// ScanSlotLeaseValid 判断非任务持有者的 lease 是否仍然有效。
func ScanSlotLeaseValid(owner string, token uint64) bool {
	return scanSlotLeaseOwnerValid(owner, token)
}

func resetScanSlotLeaseForTest() {
	scanSlotLease.mu.Lock()
	scanSlotLease.jobID, scanSlotLease.token = "", 0
	scanSlotLease.expires = time.Time{}
	scanSlotLease.mu.Unlock()
}
