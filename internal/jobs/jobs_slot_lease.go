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
	mu          sync.Mutex
	jobID       string
	token       uint64
	seq         uint64
	expires     time.Time
	queuedSince time.Time
	// job/auxSlot 记录该 lease 对应的任务及其独占辅助槽位，租约到期时一并回收，
	// 避免共享扫描槽恢复后 Fix/Download/Cue/Lossless/Auto 仍永久 409。
	job     *Job
	auxSlot string
}

var (
	scanSlotLease        scanSlotLeaseState
	scanSlotLeaseTTL     = 45 * time.Minute
	scanSlotQueueMaxWait = 2 * time.Hour
	scanSlotStuckGrace   = 2 * time.Minute
	scanSlotJanitorOnce  sync.Once
	scanSlotSweepEvery   = 30 * time.Second
	scanSlotNowForTest   func() time.Time
	// scanSlotHeartbeatEvery 是非任务持有者（手动写入）的续租间隔；只影响
	// StartScanSlotHeartbeat，测试可调短。
	scanSlotHeartbeatEvery = time.Minute
	// scanSlotHeartbeatMax 是手动写入租约的无进展上限：调用方通过
	// TouchScanSlotHeartbeat 上报进展，连续这么久没有进展才回收槽位。
	scanSlotHeartbeatMax = 10 * time.Minute
	scanSlotHeartbeats   = struct {
		sync.Mutex
		m map[uint64]*slotHeartbeat
	}{m: map[uint64]*slotHeartbeat{}}
)

type slotHeartbeat struct {
	stop, done   chan struct{}
	lastProgress time.Time
}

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
	auxSlot := jobAuxSlotKind(j)
	token := claimScanSlotLeaseOwner(j.ID, j, auxSlot)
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

// jobAuxSlotKind 返回任务除扫描槽位外还占用的独占槽位类型。
// 这些标志必须在 lease 到期时一起回收，否则卡死任务会让同类功能一直 409。
func jobAuxSlotKind(j *Job) string {
	if j == nil {
		return ""
	}
	switch {
	case j.HoldsAutoSlot.Load():
		return "auto"
	case j.HoldsDownloadSlot.Load():
		return "download"
	case j.HoldsFixSlot.Load():
		return "fix"
	case j.HoldsCueSlot.Load():
		return "cue"
	case j.HoldsLosslessSlot.Load():
		return "lossless"
	default:
		return ""
	}
}

func clearAuxSlot(kind string) {
	switch kind {
	case "auto":
		AutoJobBusy.Store(false)
	case "download":
		DownloadJobBusy.Store(false)
	case "fix":
		FixJobBusy.Store(false)
	case "cue":
		cueSlot.running.Store(false)
	case "lossless":
		losslessJobRunning.Store(false)
	}
}

// claimScanSlotLeaseOwner 为已通过 ScanJobBusy CAS 的持有者（例如自动入库轮询）
// 登记带 TTL 的 fencing owner。job 仅在任务路径传入，用于到期时回收其辅助槽位。
func claimScanSlotLeaseOwner(owner string, job *Job, auxSlot string) uint64 {
	ensureScanSlotJanitor()
	now := scanSlotNow()
	scanSlotLease.mu.Lock()
	defer scanSlotLease.mu.Unlock()
	scanSlotLease.seq++
	token := scanSlotLease.seq
	scanSlotLease.jobID, scanSlotLease.token = owner, token
	scanSlotLease.job, scanSlotLease.auxSlot = job, auxSlot
	scanSlotLease.expires = now.Add(scanSlotLeaseTTL)
	scanSlotLease.queuedSince = now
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
	scanSlotLease.job, scanSlotLease.auxSlot = nil, ""
	scanSlotLease.expires = time.Time{}
	scanSlotLease.queuedSince = time.Time{}
	return true
}

// expireScanSlotLeases 回收已经超过 TTL 的 lease。清理 registry、释放辅助独占槽位
// 与清 ScanJobBusy 在同一把 lease 锁内完成：必须先清辅助槽位再放开 ScanJobBusy，
// 新持有者才不会在中间窗口抢到辅助槽位后又被旧清理误清。
// 排队中的任务没有 Tick/Log 心跳，等待时长不能计入 45 分钟租约：只要任务还在
// 队列里且未取消，扫盘时直接续租，避免正常排队被误判 scan_lease_expired。
func expireScanSlotLeases(now time.Time) {
	scanSlotLease.mu.Lock()
	if scanSlotLease.token == 0 || scanSlotLease.expires.IsZero() {
		scanSlotLease.mu.Unlock()
		return
	}
	job := scanSlotLease.job
	owner := scanSlotLease.jobID
	token := scanSlotLease.token
	scanSlotLease.mu.Unlock()

	queuedTimeout := false
	if job != nil && job.queuedForLeaseRenewal() {
		if renewQueuedScanSlotLeaseOwner(owner, token, now) {
			return
		}
		// 续租失败只有两种可能：owner/token 已被接管，或排队已超过上限。
		scanSlotLease.mu.Lock()
		if scanSlotLease.token != token || scanSlotLease.jobID != owner {
			scanSlotLease.mu.Unlock()
			return
		}
		queuedTimeout = !scanSlotLease.queuedSince.IsZero() && now.Sub(scanSlotLease.queuedSince) >= scanSlotQueueMaxWait
		scanSlotLease.mu.Unlock()
		if !queuedTimeout {
			return
		}
	}

	scanSlotLease.mu.Lock()
	if scanSlotLease.token != token || scanSlotLease.jobID != owner {
		scanSlotLease.mu.Unlock()
		return
	}
	if !queuedTimeout && (scanSlotLease.expires.IsZero() || now.Before(scanSlotLease.expires)) {
		scanSlotLease.mu.Unlock()
		return
	}
	aux := scanSlotLease.auxSlot
	scanSlotLease.jobID, scanSlotLease.token = "", 0
	scanSlotLease.job, scanSlotLease.auxSlot = nil, ""
	scanSlotLease.expires = time.Time{}
	scanSlotLease.queuedSince = time.Time{}
	clearAuxSlot(aux)
	ScanJobBusy.Store(false)
	scanSlotLease.mu.Unlock()
	stopScanSlotHeartbeat(token)
	if job != nil {
		if queuedTimeout {
			job.markScanQueueTimeout()
		} else {
			job.markScanLeaseExpired()
		}
	}
}

// queuedForLeaseRenewal 判断任务是否仍在所属 Manager 的待执行队列里且未取消。
// 只看 Job.Status 会被异常窗口里遗留的 queued 僵尸任务骗过：它不在 Queue 中，
// 正常收尾不会调度它，却会无限续租占住扫描槽位。
// 锁序固定为 Manager.mu -> Job.mu，与 Exec/finish 认领任务一致；owner 在入队后
// 不再变化，先单独读取它再进 Manager.mu，避免形成反向锁序。
func (j *Job) queuedForLeaseRenewal() bool {
	if j == nil {
		return false
	}
	j.mu.Lock()
	owner := j.owner
	j.mu.Unlock()
	if owner == nil {
		return false
	}
	owner.mu.Lock()
	defer owner.mu.Unlock()
	inQueue := false
	for _, q := range owner.Queue {
		if q != nil && q.ID == j.ID {
			inQueue = true
			break
		}
	}
	if !inQueue {
		return false
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return JobState(j.Status) == JobQueued && !j.cancel
}

// renewQueuedScanSlotLeaseOwner 给排队中的任务续租。与普通续租不同，这里允许
// 已到期的 lease 继续由原 owner 续上：排队任务本身没有心跳，属于正常等待。
func renewQueuedScanSlotLeaseOwner(owner string, token uint64, now time.Time) bool {
	if token == 0 {
		return false
	}
	scanSlotLease.mu.Lock()
	defer scanSlotLease.mu.Unlock()
	if scanSlotLease.token != token || scanSlotLease.jobID != owner {
		return false
	}
	if !scanSlotLease.queuedSince.IsZero() && now.Sub(scanSlotLease.queuedSince) >= scanSlotQueueMaxWait {
		return false
	}
	scanSlotLease.expires = now.Add(scanSlotLeaseTTL)
	return true
}

// markScanLeaseExpired 在租约已被回收后把仍停在 queued/running/cancelling 的任务
// 落到明确终态并释放闭包，避免前端一直看到“取消中”且历史任务钉住大快照。
// 排队任务若在异常窗口被回收，还必须从队列摘掉，不能把终态任务留在 Queue 里
// 虚增后续任务的 queue_pos。
func (j *Job) markScanLeaseExpired() {
	j.markScanLeaseTerminated("scan_lease_expired", "扫描槽位租约已过期，任务已自动终止")
}

func (j *Job) markScanQueueTimeout() {
	j.markScanLeaseTerminated("scan_queue_timeout", "排队等待超过 2 小时，任务已自动终止")
}

// markScanLeaseTerminated 在租约已被回收后把仍停在 queued/running/cancelling 的任务
// 落到明确终态并释放闭包，避免前端一直看到“取消中”且历史任务钉住大快照。
// 已请求取消的任务记为 cancelled，而不是 error。
func (j *Job) markScanLeaseTerminated(reason, msg string) {
	if j == nil {
		return
	}
	j.mu.Lock()
	wasQueued := j.Status == string(JobQueued)
	owner := j.owner
	cancelled := j.cancel
	target := JobError
	if cancelled {
		target = JobCancelled
		reason = "cancel_lease_expired"
	}
	switched := false
	if !JobState(j.Status).terminal() {
		if !cancelled && j.abortMsg == "" {
			j.abortMsg = msg
		}
		switched = j.transitionLocked(target, reason)
		if switched {
			j.Ended = time.Now()
			j.Run = nil
		}
	}
	stop := j.stop
	j.mu.Unlock()
	if wasQueued {
		if owner == nil {
			owner = Default
		}
		if owner != nil {
			owner.DropQueued(j.ID)
		}
		j.ReleaseQueuedSlots()
	}
	if switched {
		logMsg := msg
		if cancelled {
			logMsg = "任务已取消（扫描槽位租约已过期）"
		}
		JobLogf(j.ID, "WARN", logMsg)
	}
	// 运行中任务租约到期也必须走 finish 收尾，否则 Running 槽位永久泄漏。
	if !wasQueued && owner != nil {
		owner.finish(j)
	} else if stop != nil {
		stop()
	}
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
		scanSlotLease.job, scanSlotLease.auxSlot = nil, ""
		scanSlotLease.expires = time.Time{}
		scanSlotLease.queuedSince = time.Time{}
		scanSlotLease.mu.Unlock()
		return true
	}
	scanSlotLease.mu.Lock()
	if scanSlotLease.token != token || scanSlotLease.jobID != j.ID {
		scanSlotLease.mu.Unlock()
		return false
	}
	scanSlotLease.jobID, scanSlotLease.token = "", 0
	scanSlotLease.job, scanSlotLease.auxSlot = nil, ""
	scanSlotLease.expires = time.Time{}
	scanSlotLease.queuedSince = time.Time{}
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

// StartScanSlotHeartbeat 为手动写入等长请求续租并监控进展：连续无进展达到
// scanSlotHeartbeatMax（可变参数可覆盖）即回收槽位，避免挂死永久占槽；
// ReleaseScanSlot 停止心跳，token 失效时心跳自动退出。
func StartScanSlotHeartbeat(owner string, token uint64, maxHold ...time.Duration) {
	if token == 0 {
		return
	}
	limit := scanSlotHeartbeatMax
	if len(maxHold) > 0 {
		limit = maxHold[0]
	}
	hb := &slotHeartbeat{stop: make(chan struct{}), done: make(chan struct{}), lastProgress: time.Now()}
	stopScanSlotHeartbeat(token)
	scanSlotHeartbeats.Lock()
	scanSlotHeartbeats.m[token] = hb
	scanSlotHeartbeats.Unlock()
	go func() {
		defer close(hb.done)
		ticker := time.NewTicker(scanSlotHeartbeatEvery)
		defer ticker.Stop()
		for {
			select {
			case <-hb.stop:
				return
			case <-ticker.C:
				scanSlotHeartbeats.Lock()
				expired := limit > 0 && time.Since(hb.lastProgress) >= limit
				current := scanSlotHeartbeats.m[token] == hb
				if expired && current {
					delete(scanSlotHeartbeats.m, token)
				}
				scanSlotHeartbeats.Unlock()
				if expired {
					if current {
						ReleaseScanSlot(owner, token)
					}
					return
				}
				if !RenewScanSlot(owner, token) {
					return
				}
			}
		}
	}()
}

// TouchScanSlotHeartbeat 标记手动写入仍在推进，刷新该 token 的无进展计时；失效 token 静默忽略。
func TouchScanSlotHeartbeat(token uint64) {
	if token == 0 {
		return
	}
	scanSlotHeartbeats.Lock()
	if hb := scanSlotHeartbeats.m[token]; hb != nil {
		hb.lastProgress = time.Now()
	}
	scanSlotHeartbeats.Unlock()
}

func stopScanSlotHeartbeat(token uint64) {
	scanSlotHeartbeats.Lock()
	hb := scanSlotHeartbeats.m[token]
	delete(scanSlotHeartbeats.m, token)
	scanSlotHeartbeats.Unlock()
	if hb == nil {
		return
	}
	close(hb.stop)
	<-hb.done
}

func stopAllScanSlotHeartbeats() {
	scanSlotHeartbeats.Lock()
	all := make([]*slotHeartbeat, 0, len(scanSlotHeartbeats.m))
	for token, hb := range scanSlotHeartbeats.m {
		all = append(all, hb)
		delete(scanSlotHeartbeats.m, token)
	}
	scanSlotHeartbeats.Unlock()
	for _, hb := range all {
		close(hb.stop)
	}
	for _, hb := range all {
		<-hb.done
	}
}

// ClaimScanSlot 是给非任务路径（如封面缓存 GC）使用的统一槽位获取入口：
// CAS 占位并登记带 TTL 的 lease，失败返回 false。
func ClaimScanSlot(owner string) (uint64, bool) {
	if !ScanJobBusy.CompareAndSwap(false, true) {
		return 0, false
	}
	return claimScanSlotLeaseOwner(owner, nil, ""), true
}

// ReleaseScanSlot 只在 owner/token 仍有效时释放槽位，迟到释放不会清掉新持有者。
func ReleaseScanSlot(owner string, token uint64) {
	stopScanSlotHeartbeat(token)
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
	stopAllScanSlotHeartbeats()
	scanSlotLease.mu.Lock()
	scanSlotLease.jobID, scanSlotLease.token = "", 0
	scanSlotLease.job, scanSlotLease.auxSlot = nil, ""
	scanSlotLease.expires = time.Time{}
	scanSlotLease.queuedSince = time.Time{}
	scanSlotLease.mu.Unlock()
}
