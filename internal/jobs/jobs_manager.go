package jobs

// 任务调度：并行槽位、提交/执行、僵尸看门狗、收尾与查询。
import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobruntime"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/notify"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

type Manager struct {
	mu       sync.Mutex
	Jobs     map[string]*Job
	Order    []string
	Running  map[string]*Job
	Queue    *jobQueue
	MaxPar   int
	Tracks   library.TrackRepository
	lastDone *Job

	watchMu      sync.Mutex
	watchRunning bool
	watchCancel  context.CancelFunc
	watchDone    chan struct{}
	// notifyJob 测试可注入的通知出口；生产为 nil，走 notify.SendJobNotification。
	notifyJob func(*notify.JobNotice)
}

// NewManager 返回一个独立的 Manager，生产装配和测试隔离都走这里，不共享 Default。
func NewManager() *Manager {
	return &Manager{Jobs: map[string]*Job{}, Running: map[string]*Job{},
		Queue: newJobQueue(), MaxPar: 3}
}

// queueLocked 返回待执行队列；兼容测试里直接构造的空 Manager。调用方必须持有 m.mu。
func (m *Manager) queueLocked() *jobQueue {
	if m.Queue == nil {
		m.Queue = newJobQueue()
	}
	return m.Queue
}

var Default = NewManager()

func (m *Manager) repo() library.TrackRepository {
	if m != nil && m.Tracks != nil {
		return m.Tracks
	}
	return library.Tracks
}

// jobMaxParallel 读配置里的 jobs.max_parallel（1~8），与 1.8.38 取值一致。
func jobMaxParallel() int {
	n := store.LoadConfigSnapshot().Jobs.MaxParallel
	if n < 1 {
		n = 1
	}
	if n > 8 {
		n = 8
	}
	return n
}

// newJobC 创建带稳定标题码的任务：title 仍是中文兜底，code/params 供前端
// 按 @job/<code> 本地化动态标题（如「自动刮削（N 首）」）。
func newJobC(title, kind, code string, params model.NoteParams) *Job {
	return Default.newJobC(title, kind, code, params)
}

func (m *Manager) newJobC(title, kind, code string, params model.NoteParams) *Job {
	return m.newJobEx(title, kind, true, func(j *Job) {
		j.TitleCode = code
		j.TitleParams = core.CloneObj(params)
	})
}

// NewJob 是包级兼容入口；任务归属由调用方的 Manager 决定。

func (m *Manager) NewJob(title, kind string) *Job {
	return m.newJobEx(title, kind, true, nil)
}

// newJobEx 构造任务，并在挂入 Jobs/Order（对 /api/jobs 快照与取消接口可见）
// 之前完成槽位标记和标题/请求参数初始化。任务一暴露就可能被并发读取或取消：
// 暴露后再写字段会与 snapshot 的加锁读取形成数据竞争，也会让不持有槽位的
// 占位任务在暴露窗口内被取消时误清别的任务槽位。
func (m *Manager) newJobEx(title, kind string, holdsSlots bool, init func(*Job)) *Job {
	// 任务 ID 不作为安全凭证，但避免用可预测的 math/rand：
	// 纳秒时间戳 + crypto/rand 随机后缀，足够防碰撞。
	ctx, stop := context.WithCancel(context.Background())
	// 平台请求的「成绩单」挂在任务 ctx 上：任务里所有子流程（检索、取正文、专辑、封面）
	// 都从 cfg 取这条 ctx，收尾时一次性汇总成一行日志与 Summary 字段。
	ctx = provider.WithRunStats(ctx)
	id := newJobID()
	j := &Job{Status: "queued", Started: time.Now(), Logs: []model.JobLog{}, Summary: model.NoteParams{}, ID: id, Title: title, Kind: kind, ctx: ctx, stop: stop, finishCh: make(chan struct{})}
	j.owner = m
	// 任务一进入任务表就可能被列表接口看到并立即取消；槽位归属必须在
	// 暴露指针之前写好，否则排队扫描/全自动在极短窗口内被取消时，
	// RequestCancel 会漏放槽位，之后所有扫描/自动都被 409 卡住。
	if holdsSlots {
		j.scanSlotHeld, j.auxSlot = slotOwnershipForKind(kind)
	}
	if init != nil {
		init(j)
	}
	m.mu.Lock()
	m.Jobs[id] = j
	m.Order = append(m.Order, id)
	m.pruneOrderLocked()
	m.mu.Unlock()
	return j
}

func newJobID() string {
	return fmt.Sprintf("j%d%s", time.Now().UnixNano(), core.RandHex(4))
}

// slotOwnershipForKind 说明某类任务是否持有共享扫描槽位，以及除扫描外还占用的
// 辅助独占槽位类型。返回的字段在任务暴露前写入、之后只读，不再用多组布尔标记。
func slotOwnershipForKind(kind string) (holdsScan bool, auxSlot string) {
	switch kind {
	case "scan", "organize", "watchscan":
		return true, ""
	case "auto":
		return true, "auto"
	case "download":
		return true, "download"
	case "fix":
		return true, "fix"
	case "cue", "cue_tag":
		return true, "cue"
	case "region":
		return false, ""
	case "lossless":
		// 要过一遍全库文件做解码，与扫描共用重任务槽位：扫描会重建曲目对象，
		// 两边同时写会把刚写进去的判定字段冲掉。
		return true, "lossless"
	default:
		return false, ""
	}
}

// pruneOrderLocked 只淘汰已经结束的任务。调用方必须持有 m.mu。
// 排队/运行中的任务即使超过 60 条也不能从 order 摘掉，否则 list()/activeByKind()
// 看不到它，但它仍会在队列里执行，形成“隐形任务”并让扫描/自动互斥漏判。
func (m *Manager) pruneOrderLocked() {
	if len(m.Order) <= 60 {
		return
	}
	keep := make([]string, 0, len(m.Order))
	remove := len(m.Order) - 60
	for _, oid := range m.Order {
		old := m.Jobs[oid]
		if old == nil {
			continue
		}
		if remove > 0 {
			switch old.GetStatus() {
			case "done", "error", "cancelled":
				delete(m.Jobs, oid)
				remove--
				continue
			}
		}
		keep = append(keep, oid)
	}
	m.Order = keep
}
func (m *Manager) Submit(j *Job, fn func(j *Job)) *Job { return m.submit(j, 0, fn) }

// SubmitTask 接受实现 Task 的任务对象；新任务族不再依赖闭包适配器。
func (m *Manager) SubmitTask(j *Job, task Task) *Job {
	return m.submitTask(j, 0, task)
}

// submit 是 Submit 的实现。cap>0 时先在同一把锁里数该类型「运行+排队」的
// 数量，到上限直接返回 nil、不入队：入队闸门必须与入队同锁，否则并发点击都能
// 通过「先 ActiveCount 再 Submit」那一步，队列照样堆满。
func (m *Manager) submit(j *Job, cap int, fn func(j *Job)) *Job {
	return m.submitTask(j, cap, TaskFunc(fn))
}

func (m *Manager) submitTask(j *Job, cap int, task Task) *Job {
	j.setTask(task)
	m.mu.Lock()
	m.MaxPar = jobMaxParallel()
	if cap > 0 && m.activeOfKindLocked(j.Kind) >= cap {
		// NewJob 已经把任务挂进 Jobs/Order 并暴露给 /api/jobs；被闸门拒绝时
		// 必须同步摘掉，否则会留下一个永远 queued 的幽灵任务，闭包和任务参数
		// 还跟着常驻内存。入队闸门和清理必须在同一把 m.mu 内完成。
		m.dropNewLocked(j)
		m.mu.Unlock()
		j.setTask(nil)
		if j.stop != nil {
			j.stop()
		}
		j.ReleaseQueuedSlots()
		return nil
	}
	// 统一先入队再派发：有空闲槽位时也按等待队列顺序认领，新任务不能越过
	// 已排队的任务插队；取消接口可能在暴露后已把任务置终态，此时不再入队。
	j.mu.Lock()
	queued := j.Status == string(JobQueued)
	j.mu.Unlock()
	if queued {
		m.queueLocked().Append(j)
	}
	starts := m.dispatchLocked()
	m.mu.Unlock()
	if !queued {
		// 与旧快速启动分支一致：任务在暴露给取消接口后、提交前已被取消/置终态，
		// 不能复活，也不能把闭包、ctx 和已占槽位留在任务表里。
		j.setTask(nil)
		if j.stop != nil {
			j.stop()
		}
		j.ReleaseQueuedSlots()
	}
	for _, next := range starts {
		go m.Exec(next)
	}
	return j
}

// RefreshParallelism 在配置保存后刷新并发上限并补位派发；调高上限时
// 唤醒已有队列，调低上限时不立即撤销正在运行的任务，但后续收尾不再超配额。
func (m *Manager) RefreshParallelism() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.MaxPar = jobMaxParallel()
	starts := m.dispatchLocked()
	m.mu.Unlock()
	for _, next := range starts {
		go m.Exec(next)
	}
}

// dispatchLocked 在并发上限内按队列顺序认领任务，返回需要异步启动的任务。
// 调用方必须持有 m.mu；上限检查放在认领之前，避免 finish/Refresh 绕过 MaxPar。
func (m *Manager) dispatchLocked() []*Job {
	if m.MaxPar < 1 {
		m.MaxPar = 1
	}
	var starts []*Job
	for len(m.Running) < m.MaxPar {
		next := m.claimNextLocked()
		if next == nil {
			break
		}
		starts = append(starts, next)
	}
	return starts
}
func (m *Manager) Exec(j *Job) {
	defer func() {
		if r := recover(); r != nil {
			j.abort(fmt.Sprintf("任务异常：%v", r))
		}
		m.finish(j)
	}()
	// 排队期间如果扫描槽位 lease 已被租约清理回收，禁止再启动原任务去写盘/写库；
	// 直接走收尾（ReleaseQueuedSlots 使用旧 token，不会清掉新持有者的槽位）。
	if !j.scanSlotLeaseValid() {
		j.LogP("warn", "任务排队期间扫描槽位租约已失效，本次不再执行", "job_lease_expired", nil)
		j.SetStatus(string(JobCancelled))
		return
	}
	go func() {
		// 看门狗是 30 秒 tick 的常驻循环：它 panic 会直接终止进程，
		// 任务也就永远停在 running。单次兜底只丢一拍。
		defer store.RecoverLog("任务看门狗", nil)
		m.watchdog(j)
	}()
	j.mu.Lock()
	j.lastBeat = time.Now()
	j.mu.Unlock()
	if task := j.getRun(); task != nil {
		task.Run(j)
	}
}

// markZombie 把疑似卡死的任务标成 cancelling 并中断在途请求；running 任务不会
// 立刻释放槽位（原 goroutine 可能还阻塞在 SMB/NFS IO 里），而是把 lease 缩短到
// 宽限期：worker 在宽限期内正常收尾就按正常 release；届时仍未退出则由租约清理
// 撤销 lease 并回收槽位，原 worker 的旧 token 无法再清槽位/通过写入口校验。
func (m *Manager) markZombie(j *Job, msg string) {
	j.mu.Lock()
	if JobState(j.Status).Terminal() {
		j.mu.Unlock()
		return
	}
	// 排队中的任务从来没被 Exec 过，finish 永远不会执行。如果按 running 处理，
	// 它会一直停在 cancelling 并占着扫描/自动槽位，之后同类功能一律 409。
	// 这里按「取消排队任务」语义处理：出队 + 终止 + 释放槽位。
	if j.Status == string(JobQueued) {
		j.cancel = true
		j.abortMsg = msg
		j.transitionLocked(JobCancelled, "watchdog_queued")
		j.Run = nil // 排队任务不会走 finish，这里同步摘掉闭包与任务快照
		stop := j.stop
		j.mu.Unlock()
		j.LogP("error", msg, "job_stalled", nil)
		if stop != nil {
			stop()
		}
		m.DropQueued(j.ID)
		j.ReleaseQueuedSlots()
		return
	}
	j.cancel = true
	j.abortMsg = msg
	j.transitionLocked(JobCancelling, "watchdog_running")
	stop := j.stop
	token := j.scanLease
	j.mu.Unlock()
	if token != 0 {
		scanSlot.Shorten(scanJobOwner, token, time.Now().Add(scanSlotStuckGrace))
	}
	j.LogP("error", msg, "job_stalled", nil)
	if stop != nil {
		stop()
	}
}

// watchdog 监控「运行中但长时间没有任何进度/日志」的任务。NAS 上的 SMB/
// NFS 挂载可能永久阻塞 Read，单靠 ctx 取消不一定能唤醒底层 IO；这里先标记
// 僵尸状态并中断在途请求，同时把 lease 缩到宽限期：worker 及时收尾会正常释放，
// 超过宽限期仍未退出就由租约清理回收槽位，旧 worker 的旧 token 不能通过写入口校验。
func (m *Manager) watchdog(j *Job) {
	const idleLimit = 30 * time.Minute
	policy := jobruntime.WatchdogPolicy{Tick: 30 * time.Second, IdleLimit: idleLimit}
	policy.Run(j.finishCh, func() bool { return j.finished.Load() }, j.GetStatus, j.IdleFor,
		func(time.Duration) {
			m.markZombie(j, fmt.Sprintf("任务超过 %d 分钟没有任何进度，已判定卡死并取消；若 %d 秒内仍未退出，将回收扫描槽位", int(idleLimit.Minutes()), int(scanSlotStuckGrace.Seconds())))
		})
}

// dropNewLocked 把刚创建但被队列闸门拒绝的任务从任务表和顺序表摘掉。
// 调用方必须已持 m.mu；不能在锁内调 setRun（Job.mu），避免和 finish 的
// Manager.mu -> Job.mu 锁序反向。
func (m *Manager) dropNewLocked(j *Job) {
	delete(m.Jobs, j.ID)
	for i, id := range m.Order {
		if id == j.ID {
			m.Order = append(m.Order[:i], m.Order[i+1:]...)
			break
		}
	}
}

// activeOfKindLocked 返回某类任务「正在运行 + 排队」的数量，调用方必须已持 m.mu。
// 只读 Kind 字段（创建后不再改），不碰每个任务的 Job.mu，避免 Default.mu
// 与 Job.mu 的锁序问题。
func (m *Manager) activeOfKindLocked(kind string) int {
	n := 0
	for _, j := range m.Running {
		if j.Kind == kind {
			n++
		}
	}
	m.queueLocked().Range(func(q *Job) bool {
		if q != nil && q.Kind == kind {
			n++
		}
		return true
	})
	return n
}

// finish 是调度收尾入口：Exec 退出（正常、panic 或租约回收后迟到返回）时调用，
// finishOnce 保证只会释放一次槽位、只摘除一次 Running、只调度一次下一任务。
// 租约回收只负责落终态与停掉看门狗，必须等旧 worker 真正退出后才允许走到这里。
func (m *Manager) finish(j *Job) {
	j.finishOnce.Do(func() {
		j.mu.Lock()
		if j.Ended.IsZero() {
			j.Ended = time.Now()
		}
		j.finalStatusLocked()
		stop := j.stop
		j.Run = nil // 闭包持有整库快照，收尾立刻摘掉，否则历史任务会把曲库钉在内存里
		j.mu.Unlock()
		cleanupAfterRun(j, stop)
		// 收尾只碰自己归属的 Manager：测试与多实例会把包级 Default 整个替换，
		// 若在这里读 Default，异步 finish 会与替换写并发（-race 必报）。
		mgr := j.owner
		if mgr == nil {
			mgr = m
		}
		if mgr == nil {
			mgr = Default
		}
		mgr.mu.Lock()
		delete(mgr.Running, j.ID)
		mgr.lastDone = j
		// 收尾时同步一次配置：运行中调低 jobs.max_parallel 后，后续认领必须
		// 按新上限检查，不能每完成一个任务仍无条件拉起一个等待任务。
		mgr.MaxPar = jobMaxParallel()
		starts := mgr.dispatchLocked()
		mgr.mu.Unlock()
		if jobShouldNotify(j) {
			go func() {
				// 通知失败（SMTP/Webhook 抖动）不能带崩进程，任务本身已经落盘。
				defer store.RecoverLog("任务通知", nil)
				mgr.sendJobNotification(jobNoticeFromSnapshot(j.Snapshot()))
			}()
		}
		for _, next := range starts {
			go mgr.Exec(next)
		}
		// finished 是「调度收尾已完成」的观察位：终态、槽位释放、清理、Running
		// 摘除与下一批任务认领都必须先发生；观察方看到 true 时不应再看到中间态。
		// finishCh 同步关闭给看门狗退出，租约回收提前关闭同样由 Once 保证幂等。
		j.closeFinishCh()
		j.finished.Store(true)
	})
}

// claimNextLocked 原子认领队列中第一个仍可运行的任务，并摘除它之前已取消/
// 已收尾的失效项；调用方必须持有 m.mu。claimRunning 与 RequestCancel 共用
// q.mu，所以被取消的任务不会复活，其余队列项保持原顺序等待下一次认领。
func (m *Manager) claimNextLocked() *Job {
	q := m.queueLocked()
	items := q.Items()
	kept := make([]*Job, 0, len(items))
	var next *Job
	for _, cand := range items {
		if cand == nil {
			continue
		}
		if next != nil {
			kept = append(kept, cand)
			continue
		}
		if cand.claimRunning() {
			next = cand
			m.Running[cand.ID] = cand
		}
	}
	q.Replace(kept)
	return next
}

// cleanupAfterRun 在任务收尾时取成绩单、释放任务资源并清曲库视图缓存。
// 曲库视图有 2 秒版本漂移宽限，任务结束立刻清一次，前端收尾刷新不会读到
// 任务期间残留的旧视图；成绩单必须在 stop() 前取，日志才能赶在结束前落进去。
func cleanupAfterRun(j *Job, stop func()) {
	j.recordSourceStats()
	store.LibraryCache().Reset()
	if stop != nil {
		stop()
	}
	j.ReleaseQueuedSlots()
}

// jobShouldNotify 决定任务结束是否发任务级通知。实时监控的分批任务带
// SuppressNotify，由 runWatchAutoScrape 汇总后统一发一条。
func jobShouldNotify(j *Job) bool {
	if j == nil || j.SuppressNotify {
		return false
	}
	return j.Kind == "download" || j.Kind == "auto"
}

func (m *Manager) sendJobNotification(n *notify.JobNotice) {
	if m != nil && m.notifyJob != nil {
		m.notifyJob(n)
		return
	}
	notify.SendJobNotification(n)
}

// activeByKind 返回同类任务里正在运行 / 排队 / 取消中的一个。
// 连续点「扫描」时用它挡住重复任务：全量扫描本身很重，堆叠只会互相拖慢。
func (m *Manager) ActiveByKind(kind string) *Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range m.Order {
		j := m.Jobs[id]
		if j == nil || j.Kind != kind {
			continue
		}
		switch j.GetStatus() {
		case "running", "cancelling", "queued":
			return j
		}
	}
	return nil
}

// DropQueued 在取消排队任务时把它从待执行队列移除。调用方必须已经释放
// Job.mu，避免与 Exec 里「Default.mu -> claimRunning 的 Job.mu」形成反向锁序。
func (m *Manager) DropQueued(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.Queue == nil {
		return
	}
	m.Queue.RemoveFirst(func(q *Job) bool { return q != nil && q.ID == id })
}
func (m *Manager) List() (running []model.JobSnapshot, queued []model.JobSnapshot) {
	type listItem struct {
		job *Job
		pos int
	}
	m.mu.Lock()
	items := make([]listItem, 0, len(m.Order))
	queuePos := make(map[string]int, m.queueLocked().Len())
	pos := 1
	m.queueLocked().Range(func(q *Job) bool {
		if q != nil {
			queuePos[q.ID] = pos
			pos++
		}
		return true
	})
	for _, id := range m.Order {
		if job := m.Jobs[id]; job != nil {
			// 只取指针与队列位置；Job 锁统一在释放 Manager 锁后再拿，避免阻塞入队/取消。
			items = append(items, listItem{job: job, pos: queuePos[id]})
		}
	}
	m.mu.Unlock()
	fallbackPos := pos
	for _, it := range items {
		st := it.job.GetStatus()
		if st == "running" || st == "cancelling" {
			running = append(running, it.job.Snapshot())
		} else if st == "queued" {
			p := it.pos
			if p == 0 {
				// 状态已是 queued 但已不在队列的极端过渡态：补顺序号而不是显示 0。
				p = fallbackPos
				fallbackPos++
			}
			it.job.setQPos(p)
			queued = append(queued, it.job.Snapshot())
		}
	}
	return
}

// LastDoneSnapshot 返回最近一个已结束任务的快照；没有任务时返回 nil。
func (m *Manager) LastDoneSnapshot() *model.JobSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lastDone == nil {
		return nil
	}
	snap := m.lastDone.Snapshot()
	return &snap
}
func (m *Manager) Get(id string) *Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.Jobs[id]
}

// jobNoticeFromSnapshot 把任务快照转换为通知域的输入。
// 任务摘要保留给前端的历史字段形态在这里统一读取，notify 包只接收明确字段。
func jobNoticeFromSnapshot(snap model.JobSnapshot) *notify.JobNotice {
	sum := snap.Summary
	s := notify.JobSummary{
		Scope:              core.Str(sum["scope"]),
		Downloaded:         int(core.NumOr(sum["downloaded"], 0)),
		AxisDownloaded:     int(core.NumOr(sum["axis_downloaded"], 0)),
		Fixed:              int(core.NumOr(sum["fixed"], 0)),
		Formatted:          int(core.NumOr(sum["formatted"], 0)),
		Tagged:             int(core.NumOr(sum["tagged"], 0)),
		Covers:             int(core.NumOr(sum["covers"], 0)),
		AlbumResolved:      int(core.NumOr(sum["album_resolved"], 0)),
		AlbumFailed:        int(core.NumOr(sum["album_failed"], 0)),
		SaveFailed:         int(core.NumOr(sum["save_failed"], 0)),
		DownloadFailed:     int(core.NumOr(sum["download_failed"], 0)),
		FailedCount:        snapshotListCount(sum["failed"]),
		FirstFailureReason: snapshotFirstFailureReason(sum["failed"]),
		Error:              core.Str(sum["error"]),
	}
	if b, ok := sum["dry_run"].(bool); ok {
		s.DryRun = b
	}
	return &notify.JobNotice{
		Status:  snap.Status,
		Kind:    snap.Kind,
		Title:   snap.Title,
		Summary: s,
	}
}

// AnyJobBusy 报告是否还有任何后台任务/维护任务在运行（供优雅退出等待）。
// 覆盖扫描、自动、下载、修复、CUE 槽位，以及自动刮削、地区识别与无损检测。
func AnyJobBusy() bool {
	return ScanSlotHeld() || AutoJobBusy.Held() || DownloadJobBusy.Held() || FixJobBusy.Held() ||
		cueSlot.Held() || AutoScrapeBusy.Load() || regionSlot.Held() || losslessSlot.Held()
}

// snapshotListCount 读取任务摘要里的失败明细（[]map[string]any 或 []interface{}，
// 历史快照两种都出现过）。
func snapshotListCount(v interface{}) int {
	switch x := v.(type) {
	case []map[string]any:
		return len(x)
	case []interface{}:
		return len(x)
	}
	return 0
}

func snapshotFirstFailureReason(v interface{}) string {
	switch x := v.(type) {
	case []map[string]any:
		if len(x) > 0 {
			return strings.TrimSpace(core.Str(x[0]["reason"]))
		}
	case []model.NoteParams:
		if len(x) > 0 {
			return strings.TrimSpace(core.Str(x[0]["reason"]))
		}
	case []interface{}:
		if len(x) > 0 {
			if o, ok := noteRow(x[0]); ok {
				return strings.TrimSpace(core.Str(o["reason"]))
			}
		}
	}
	return ""
}
