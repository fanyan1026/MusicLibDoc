package jobs

// 共享扫描槽位：命名独占槽位、fencing token、TTL 续租与过期回收。
//
// 租约有 TTL：正常任务通过任务心跳续租；看门狗判定卡死后把租约缩短到一个短暂
// 宽限期，到期仍无心跳就撤销 lease 并回收槽位，让后续扫描/整理可以恢复。
// 旧 worker 仍持有旧 token，所有释放/提交写入口都必须校验 lease 仍然有效，迟到
// 的释放既清不掉新持有者，旧 worker 也不能再提交曲库/覆盖新任务结果。
//
// 只有显式 claim 的 job 参与 fencing；测试/旧路径手工构造的 Job token 为 0，
// 保持原来的释放语义，避免为了 fencing 改坏大量夹具。
import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/jobruntime"
)

const scanJobOwner = "job"

// scanSlotJobMeta 把槽位 meta 与 Job 的绑定延后到 Job 构造完成、暴露之前：
// TryAcquire 先于 newJobEx（槽位抢不到就不创建任务），init 里再绑定 job 指针。
// 使用原子指针，避免过期清理器与任务创建并发读写。
type scanSlotJobMeta struct {
	job atomic.Pointer[Job]
}

func (m *scanSlotJobMeta) bind(j *Job) {
	if m != nil {
		m.job.Store(j)
	}
}

func (m *scanSlotJobMeta) load() *Job {
	if m == nil {
		return nil
	}
	return m.job.Load()
}

var (
	scanSlotLeaseTTL     = 45 * time.Minute
	scanSlotQueueMaxWait = 2 * time.Hour
	scanSlot             = jobruntime.NewTimedSlot("scan", scanSlotLeaseTTL, scanSlotQueueMaxWait)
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

// reserveScanJobSlot 在创建任务前预占共享扫描槽位；拿不到时调用方直接返回 nil，
// 不会创建半成品任务。Meta 里的 Job 指针由 attachScanLease 在暴露前绑定。
func reserveScanJobSlot() (jobruntime.Lease, *scanSlotJobMeta, bool) {
	ensureScanSlotJanitor()
	meta := &scanSlotJobMeta{}
	lease, ok := scanSlot.TryAcquireAt(scanJobOwner, meta, scanSlotNow())
	return lease, meta, ok
}

func attachScanLease(j *Job, lease jobruntime.Lease, meta *scanSlotJobMeta) {
	if j == nil || lease.Token() == 0 {
		return
	}
	meta.bind(j)
	j.scanLease = lease.Token()
}

// claimScanSlotLease 是测试/兼容路径的领取入口：直接尝试占用槽位并登记 token。
// 生产启动路径先 reserveScanJobSlot 再在 newJobEx 的 init 中 attachScanLease，
// 避免任务已经暴露后才写 token。
func (j *Job) claimScanSlotLease() {
	if j == nil {
		return
	}
	j.mu.Lock()
	released := j.slotsReleased.Load() || JobState(j.Status).Terminal()
	j.mu.Unlock()
	if released {
		return
	}
	meta := &scanSlotJobMeta{}
	meta.bind(j)
	lease, ok := scanSlot.TryAcquireAt(scanJobOwner, meta, scanSlotNow())
	if !ok {
		return
	}
	j.mu.Lock()
	j.scanLease = lease.Token()
	released = j.slotsReleased.Load()
	j.mu.Unlock()
	if released {
		scanSlot.Release(scanJobOwner, lease.Token())
		j.mu.Lock()
		if j.scanLease == lease.Token() {
			j.scanLease = 0
		}
		j.mu.Unlock()
	}
}

// jobAuxSlotKind 返回任务除扫描槽位外还占用的独占槽位类型（暴露前只读字段）。
// 这些类型必须在 lease 到期时一起回收，否则卡死任务会让同类功能一直 409。
func jobAuxSlotKind(j *Job) string {
	if j == nil {
		return ""
	}
	return j.auxSlot
}

func clearAuxSlot(kind string) {
	switch kind {
	case "auto":
		AutoJobBusy.Revoke()
	case "download":
		DownloadJobBusy.Revoke()
	case "fix":
		FixJobBusy.Revoke()
	case "cue":
		cueSlot.Revoke()
	case "lossless":
		losslessSlot.Revoke()
	}
}

// expireScanSlotLeases 回收已经超过 TTL 的 lease。清理槽位、释放辅助独占槽位
// 与放开共享扫描槽位在 jobruntime.ReclaimDue 的同一把锁内完成：必须先清辅助槽位
// 再放开扫描槽位，新持有者才不会在中间窗口抢到辅助槽位后又被旧清理误清。
// 排队中的任务没有 Tick/Log 心跳，等待时长不能计入 45 分钟租约：只要任务还在
// 队列里且未取消，扫盘时直接续租，避免正常排队被误判 scan_lease_expired。
func expireScanSlotLeases(now time.Time) {
	snap := scanSlot.Snapshot()
	if !snap.Held || snap.Token == 0 || snap.Expires.IsZero() {
		return
	}
	meta, _ := snap.Meta.(*scanSlotJobMeta)
	job := meta.load()
	queued := job != nil && job.queuedForLeaseRenewal()
	if queued && scanSlot.RenewQueued(snap.Owner, snap.Token, now) {
		return
	}
	_, reason, reclaimed := scanSlot.ReclaimDue(snap.Owner, snap.Token, now, queued, func(any) {
		if job != nil {
			clearAuxSlot(jobAuxSlotKind(job))
		}
	})
	if !reclaimed {
		return
	}
	stopScanSlotHeartbeat(snap.Token)
	if job == nil {
		return
	}
	if reason == jobruntime.ReclaimQueueTimeout {
		job.markScanQueueTimeout()
		return
	}
	job.markScanLeaseExpired()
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
	if !JobState(j.Status).Terminal() {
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

// releaseScanSlotLease 返回 true 表示调用者有权清掉自己的辅助槽位。
func (j *Job) releaseScanSlotLease() bool {
	if j == nil {
		return true
	}
	token := j.scanSlotLeaseToken()
	if token == 0 {
		// 未 claim 的旧路径：没有 token 就没有所有权；只有槽位本来就空闲时
		// 才允许继续清理辅助槽位，否则迟到收尾可能误伤新持有者。
		return !scanSlot.Held()
	}
	if !scanSlot.Release(scanJobOwner, token) {
		return false
	}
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
	return scanSlot.Valid(scanJobOwner, token, scanSlotNow())
}

// renewScanSlotLease 给本任务持有的 lease 续租；已取消/已收尾的任务不再续租。
func (j *Job) renewScanSlotLease() {
	if j == nil {
		return
	}
	j.mu.Lock()
	token := j.scanLease
	status := JobState(j.Status)
	expired := j.cancel || status.Terminal() || status == JobCancelling
	j.mu.Unlock()
	if token == 0 || expired {
		return
	}
	scanSlot.Renew(scanJobOwner, token, scanSlotNow())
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
// 占位并登记带 TTL 的 lease，失败返回 false。
func ClaimScanSlot(owner string) (uint64, bool) {
	ensureScanSlotJanitor()
	lease, ok := scanSlot.TryAcquireAt(owner, nil, scanSlotNow())
	if !ok {
		return 0, false
	}
	return lease.Token(), true
}

// ReleaseScanSlot 只在 owner/token 仍有效时释放槽位，迟到释放不会清掉新持有者。
func ReleaseScanSlot(owner string, token uint64) {
	stopScanSlotHeartbeat(token)
	scanSlot.Release(owner, token)
}

// RenewScanSlot 给非任务持有者续租。
func RenewScanSlot(owner string, token uint64) bool {
	return scanSlot.Renew(owner, token, scanSlotNow())
}

// ScanSlotLeaseValid 判断非任务持有者的 lease 是否仍然有效。
func ScanSlotLeaseValid(owner string, token uint64) bool {
	return scanSlot.Valid(owner, token, scanSlotNow())
}

// ScanSlotHeld 报告共享扫描/重任务槽位是否被占用。
func ScanSlotHeld() bool {
	return scanSlot.Held()
}

func resetScanSlotLeaseForTest() {
	stopAllScanSlotHeartbeats()
	scanSlot.Revoke()
}
