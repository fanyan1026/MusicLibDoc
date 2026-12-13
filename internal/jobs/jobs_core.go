package jobs

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/notify"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func (j *Job) Logf(level, msg string) {
	j.logf(level, msg, "", nil)
}

// LogC 记一条固定日志：msg 是中文兜底，code 供前端按 @joblog/<code> 本地化。
func (j *Job) LogC(level, msg, code string) {
	j.logf(level, msg, code, nil)
}

// LogP 记一条带参数的日志：msg 是中文兜底，code + params 供前端本地化。
func (j *Job) LogP(level, msg, code string, params core.Obj) {
	j.logf(level, msg, code, params)
}

func (j *Job) logf(level, msg, code string, params core.Obj) {
	level = strings.ToLower(level)
	// info 日志里的 detail 也可能是正常核对结果，只有错误/告警才把无码
	// detail 解释为内部错误；历史 info 日志继续走旧文案兼容。
	if level == "error" || level == "warn" {
		params = core.EnsureDetailCode(params)
	}
	j.mu.Lock()
	j.lastBeat = time.Now()
	entry := core.Obj{
		"t": time.Now().Format("15:04:05"),
		"l": level,
		"m": msg,
	}
	if code != "" {
		entry["log_code"] = code
	}
	if len(params) > 0 {
		entry["log_params"] = core.CloneObj(params)
	}
	j.Logs = append(j.Logs, entry)
	if len(j.Logs) > 400 {
		j.Logs = j.Logs[len(j.Logs)-400:]
	}
	j.mu.Unlock()
	Logf(strings.ToUpper(level), msg)
}

func (j *Job) GetStatus() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.Status
}

func (j *Job) setQPos(n int) {
	j.mu.Lock()
	j.QPos = n
	j.mu.Unlock()
}

func (j *Job) SetStage(stage, msg string) {
	j.mu.Lock()
	j.lastBeat = time.Now()
	j.Stage = stage
	if msg != "" {
		j.Message = msg
		j.MessageCode = ""
		j.MessageParams = nil
	}
	j.mu.Unlock()
}

// SetStageC 在保留中文 message 兜底的同时记录稳定的消息 code 和参数，
// 前端优先按 code 做本地化。老客户端继续显示中文。
func (j *Job) SetStageC(stage, msg, code string, params core.Obj) {
	params = core.EnsureDetailCode(params)
	j.mu.Lock()
	j.lastBeat = time.Now()
	j.Stage = stage
	if msg != "" {
		j.Message = msg
		j.MessageCode = code
		j.MessageParams = core.CloneObj(params)
	}
	j.mu.Unlock()
}

// SetStatus / SetSummary / SetTotal 给任务字段加锁，避免轮询时读到半写状态的字符串/指针。
func (j *Job) SetStatus(s string) {
	j.mu.Lock()
	j.Status = s
	j.mu.Unlock()
}

func (j *Job) SetSummary(sum core.Obj) {
	j.mu.Lock()
	j.Summary = sum
	j.mu.Unlock()
}

// AddSummary 在不覆盖已有统计的前提下补一个字段（例如「体检没起来」）。
func (j *Job) AddSummary(key string, val interface{}) {
	j.mu.Lock()
	if j.Summary == nil {
		j.Summary = core.Obj{}
	}
	j.Summary[key] = val
	j.mu.Unlock()
}

// AddLiveItem 记录一条运行中结果。匹配任务是长任务，前端靠 /api/jobs 的
// 快照静默刷新列表；这里只保留最近一段，避免快照随专辑数量无限增大。
func (j *Job) AddLiveItem(it core.Obj) {
	j.mu.Lock()
	j.LiveItems = append(j.LiveItems, it)
	if len(j.LiveItems) > 40 {
		j.LiveItems = j.LiveItems[len(j.LiveItems)-40:]
	}
	j.mu.Unlock()
}

func (j *Job) SetTotal(n int) {
	j.mu.Lock()
	j.lastBeat = time.Now()
	j.Total = n
	j.mu.Unlock()
}

func (j *Job) Tick(progress int, msg string) {
	j.mu.Lock()
	j.lastBeat = time.Now()
	j.Progress = progress
	if msg != "" {
		j.Message = msg
		j.MessageCode = ""
		j.MessageParams = nil
	}
	j.mu.Unlock()
}

// TickC 在保留中文进度文案的同时记录稳定的 message code 和参数。进度文案
// 是「固定句式 + 计数」时用这里，别让英文界面只能靠中文原文兜底。
func (j *Job) TickC(progress int, msg, code string, params core.Obj) {
	params = core.EnsureDetailCode(params)
	j.mu.Lock()
	j.lastBeat = time.Now()
	j.Progress = progress
	if msg != "" {
		j.Message = msg
		j.MessageCode = code
		j.MessageParams = core.CloneObj(params)
	}
	j.mu.Unlock()
}

func (j *Job) IdleFor() time.Duration {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.lastBeat.IsZero() {
		return time.Since(j.Started)
	}
	return time.Since(j.lastBeat)
}

func (j *Job) abort(msg string) {
	j.mu.Lock()
	if j.Status == "done" || j.Status == "error" || j.Status == "cancelled" {
		j.mu.Unlock()
		return
	}
	j.cancel = true
	j.abortMsg = msg
	j.Status = "error"
	stop := j.stop
	j.mu.Unlock()
	j.LogP("error", msg, "job_aborted", nil)
	if stop != nil {
		stop()
	}
}

func (j *Job) Cancelled() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.cancel
}

func (j *Job) RequestCancel() bool {
	j.mu.Lock()
	if j.Status == "done" || j.Status == "error" || j.Status == "cancelled" {
		j.mu.Unlock()
		return false
	}
	j.cancel = true
	// 立刻中断该任务在途的歌词源 HTTP 请求，不必等满 8 秒客户端超时。
	if j.stop != nil {
		j.stop()
	}
	wasQueued := j.Status == "queued"
	if wasQueued {
		j.Status = "cancelled"
	}
	j.mu.Unlock()
	if wasQueued {
		// 取消的任务必须从队列里移除。原先只改状态，claimRunning 永远失败，
		// 队列里的取消任务会一直积压，并把后面任务的 queue_pos 虚增。
		Default.DropQueued(j.ID)
		j.ReleaseQueuedSlots()
	}
	return true
}

func (j *Job) ReleaseQueuedSlots() {
	if !j.slotsReleased.CompareAndSwap(false, true) {
		return
	}
	if j.HoldsScanSlot.Load() || j.Kind == "scan" {
		ScanJobBusy.Store(false)
	}
	if j.HoldsAutoSlot.Load() {
		AutoJobBusy.Store(false)
	}
	if j.HoldsDownloadSlot.Load() {
		DownloadJobBusy.Store(false)
	}
	if j.HoldsFixSlot.Load() {
		FixJobBusy.Store(false)
	}
	if j.HoldsCueSlot.Load() {
		cueSlot.release(nil)
	}
	if j.HoldsRegionSlot.Load() {
		regionJobRunning.Store(false)
	}
}

// claimRunning 在任务自己的锁内完成「检查是否已取消 + 置为 running」，
// 避免上一任务结束时调度器把刚取消的排队任务复活成 running。
func (j *Job) claimRunning() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	switch j.Status {
	case "queued":
		j.Status = "running"
		return true
	default:
		return false
	}
}

func (j *Job) Snapshot() core.Obj {
	j.mu.Lock()
	defer j.mu.Unlock()
	end := j.Ended
	if end.IsZero() {
		end = time.Now()
	}
	elapsed := int(end.Sub(j.Started).Seconds())
	if j.Started.IsZero() {
		elapsed = 0
	}
	logs := make([]interface{}, 0, len(j.Logs))
	for _, l := range j.Logs {
		logs = append(logs, l)
	}
	live := make([]interface{}, 0, len(j.LiveItems))
	for _, it := range j.LiveItems {
		live = append(live, it)
	}
	// summary 必须深拷贝：AddSummary 会在任务锁外原地写这个 map，
	// 而 /api/jobs 每秒都在把快照序列化成 JSON。共享 map 会触发
	// "concurrent map read and map write" 这种 fatal error（进程直接退出）。
	out := core.Obj{
		"id": j.ID, "title": j.Title, "kind": j.Kind, "status": j.Status,
		"stage": j.Stage, "progress": j.Progress, "total": j.Total,
		"elapsed": elapsed, "message": j.Message, "logs": logs,
		"summary": core.CloneObj(j.Summary), "live_items": live,
	}
	if j.MessageCode != "" {
		out["message_code"] = j.MessageCode
		if len(j.MessageParams) > 0 {
			out["message_params"] = core.CloneObj(j.MessageParams)
		}
	}
	if j.TitleCode != "" {
		out["title_code"] = j.TitleCode
		if len(j.TitleParams) > 0 {
			out["title_params"] = core.CloneObj(j.TitleParams)
		}
	}
	if j.Status == "queued" {
		out["queue_pos"] = j.QPos
	}
	return out
}

type Manager struct {
	mu       sync.Mutex
	Jobs     map[string]*Job
	Order    []string
	Running  map[string]*Job
	Queue    []*Job
	MaxPar   int
	lastDone *Job
}

var Default = &Manager{Jobs: map[string]*Job{}, Running: map[string]*Job{}, MaxPar: 3}

// jobMaxParallel 读配置里的 jobs.max_parallel（1~8），与 1.8.38 取值一致。
func jobMaxParallel() int {
	cfg := store.LoadConfig()
	n := 3
	if j, ok := cfg["jobs"].(core.Obj); ok {
		n = int(core.NumOr(j["max_parallel"], 3))
	}
	if n < 1 {
		n = 1
	}
	if n > 8 {
		n = 8
	}
	return n
}

// NewJobC 创建带稳定标题码的任务：title 仍是中文兜底，code/params 供前端
// 按 @job/<code> 本地化动态标题（如「自动刮削（N 首）」）。
func NewJobC(title, kind, code string, params core.Obj) *Job {
	j := NewJob(title, kind)
	j.TitleCode = code
	j.TitleParams = core.CloneObj(params)
	return j
}

func NewJob(title, kind string) *Job {
	// 任务 ID 不作为安全凭证，但避免用可预测的 math/rand：
	// 纳秒时间戳 + crypto/rand 随机后缀，足够防碰撞。
	ctx, stop := context.WithCancel(context.Background())
	var suffix [4]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		var stamp [8]byte
		binary.LittleEndian.PutUint64(stamp[:], uint64(time.Now().UnixNano())) // #nosec G115 -- 当前纪元 UnixNano 必为正数
		copy(suffix[:], stamp[:4])
	}
	id := fmt.Sprintf("j%d%s", time.Now().UnixNano(), hex.EncodeToString(suffix[:]))
	j := &Job{ID: id, Title: title, Kind: kind, Status: "queued", Started: time.Now(),
		Logs: []core.Obj{}, Summary: core.Obj{}, ctx: ctx, stop: stop}
	// 任务一进入任务表就可能被列表接口看到并立即取消；槽位归属必须在
	// 暴露指针之前写好，否则排队扫描/全自动在极短窗口内被取消时，
	// RequestCancel 会看到 false 而漏放槽位，之后所有扫描/自动都被 409 卡住。
	switch kind {
	case "scan", "organize":
		j.HoldsScanSlot.Store(true)
	case "auto":
		j.HoldsAutoSlot.Store(true)
		j.HoldsScanSlot.Store(true)
	case "download":
		j.HoldsDownloadSlot.Store(true)
		j.HoldsScanSlot.Store(true)
	case "fix":
		j.HoldsFixSlot.Store(true)
		j.HoldsScanSlot.Store(true)
	case "cue", "cue_tag":
		j.HoldsCueSlot.Store(true)
		j.HoldsScanSlot.Store(true)
	case "region":
		j.HoldsRegionSlot.Store(true)
	}
	Default.mu.Lock()
	Default.Jobs[id] = j
	Default.Order = append(Default.Order, id)
	if len(Default.Order) > 60 {
		// 只淘汰已经结束的任务。排队/运行中的任务即使超过 60 条也不能从
		// order 摘掉，否则 list()/activeByKind() 看不到它，但它仍会在队列里
		// 执行，形成“隐形任务”并让扫描/自动互斥漏判。
		keep := make([]string, 0, len(Default.Order))
		remove := len(Default.Order) - 60
		for _, oid := range Default.Order {
			old := Default.Jobs[oid]
			if old == nil {
				continue
			}
			if remove > 0 {
				switch old.GetStatus() {
				case "done", "error", "cancelled":
					delete(Default.Jobs, oid)
					remove--
					continue
				}
			}
			keep = append(keep, oid)
		}
		Default.Order = keep
	}
	Default.mu.Unlock()
	return j
}

func (m *Manager) Submit(j *Job, fn func(j *Job)) *Job {
	j.Run = fn
	m.mu.Lock()
	m.MaxPar = jobMaxParallel()
	if len(m.Running) < m.MaxPar {
		// NewJob 已先把 queued 状态暴露给取消接口；首次运行也必须原子认领，
		// 否则已取消任务会复活，并在结束时误释放另一个扫描持有的槽位。
		if !j.claimRunning() {
			m.mu.Unlock()
			return j
		}
		m.Running[j.ID] = j
		m.mu.Unlock()
		go m.Exec(j)
		return j
	}
	j.mu.Lock()
	queued := j.Status == "queued"
	j.mu.Unlock()
	if queued {
		m.Queue = append(m.Queue, j)
	}
	m.mu.Unlock()
	return j
}

func (m *Manager) Exec(j *Job) {
	defer func() {
		if r := recover(); r != nil {
			j.abort(fmt.Sprintf("任务异常：%v", r))
		}
		m.finish(j)
	}()
	go m.watchdog(j)
	j.mu.Lock()
	j.lastBeat = time.Now()
	j.mu.Unlock()
	j.Run(j)
}

// markZombie 把疑似卡死的任务标成 cancelling，但不在这里 finish/释放槽位。
// 原 goroutine 可能仍阻塞在 SMB/NFS IO 里，等它真正返回后 Exec 的 defer 才会
// 调 finish 并释放槽位；在此之前保持槽位占用，避免新任务抢到同一批文件后双写。
func (m *Manager) markZombie(j *Job, msg string) {
	j.mu.Lock()
	if j.Status == "done" || j.Status == "error" || j.Status == "cancelled" {
		j.mu.Unlock()
		return
	}
	// 排队中的任务从来没被 Exec 过，finish 永远不会执行。如果按 running 处理，
	// 它会一直停在 cancelling 并占着扫描/自动槽位，之后同类功能一律 409。
	// 这里按「取消排队任务」语义处理：出队 + 终止 + 释放槽位。
	if j.Status == "queued" {
		j.cancel = true
		j.abortMsg = msg
		j.Status = "cancelled"
		stop := j.stop
		j.mu.Unlock()
		j.LogP("error", msg, "job_stalled", nil)
		if stop != nil {
			stop()
		}
		Default.DropQueued(j.ID)
		j.ReleaseQueuedSlots()
		return
	}
	j.cancel = true
	j.abortMsg = msg
	j.Status = "cancelling"
	stop := j.stop
	j.mu.Unlock()
	j.LogP("error", msg, "job_stalled", nil)
	if stop != nil {
		stop()
	}
}

// watchdog 监控「运行中但长时间没有任何进度/日志」的任务。NAS 上的 SMB/
// NFS 挂载可能永久阻塞 Read，单靠 ctx 取消不一定能唤醒底层 IO；这里只标记
// 僵尸状态并中断在途请求，槽位保留到原 goroutine 真正退出，避免并发写同一批文件。
func (m *Manager) watchdog(j *Job) {
	const idleLimit = 30 * time.Minute
	const watchdogTick = 30 * time.Second
	ticker := time.NewTicker(watchdogTick)
	defer ticker.Stop()
	for range ticker.C {
		if j.finished.Load() {
			return
		}
		if j.GetStatus() != "running" && j.GetStatus() != "cancelling" {
			continue
		}
		if idle := j.IdleFor(); idle > idleLimit {
			m.markZombie(j, fmt.Sprintf("任务超过 %d 分钟没有任何进度，已判定卡死；正在等待原任务退出，期间不释放槽位", int(idleLimit.Minutes())))
			return
		}
	}
}

// finish 是唯一的任务收尾入口。看门狗和正常结束都可能调用，finishOnce
// 保证只会释放一次槽位、只调度一次下一任务。
func (m *Manager) finish(j *Job) {
	j.finishOnce.Do(func() {
		j.finished.Store(true)
		j.mu.Lock()
		j.Ended = time.Now()
		switch {
		case j.abortMsg != "":
			j.Status = "error"
		case j.cancel:
			j.Status = "cancelled"
		}
		stop := j.stop
		j.mu.Unlock()
		if stop != nil {
			stop()
		}
		j.ReleaseQueuedSlots()
		Default.mu.Lock()
		delete(Default.Running, j.ID)
		Default.lastDone = j
		var next *Job
		if len(Default.Queue) > 0 {
			// claimRunning 与 RequestCancel 共用 q.mu，取消不会 resurrect。
			// 认领失败的项（已被取消/已收尾）必须从队列摘掉，否则它会一直
			// 占着队列位置、把后面任务的 queue_pos 虚增。
			kept := Default.Queue[:0]
			for _, q := range Default.Queue {
				if next == nil && q.claimRunning() {
					next = q
					Default.Running[q.ID] = q
					continue
				}
				kept = append(kept, q)
			}
			Default.Queue = kept
		}
		Default.mu.Unlock()
		if j.Kind == "download" || j.Kind == "auto" {
			go notify.SendJobNotification(j.Snapshot())
		}
		if next != nil {
			go Default.Exec(next)
		}
	})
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
	for i, q := range m.Queue {
		if q.ID == id {
			m.Queue = append(m.Queue[:i], m.Queue[i+1:]...)
			return
		}
	}
}

func (m *Manager) List() (running []core.Obj, queued []core.Obj) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.Order {
		job := m.Jobs[j]
		if job == nil {
			continue
		}
		st := job.GetStatus()
		if st == "running" || st == "cancelling" {
			running = append(running, job.Snapshot())
		} else if st == "queued" || st == "cancelled" {
			if st == "queued" {
				pos := 1
				for _, q := range m.Queue {
					if q.ID == job.ID {
						break
					}
					pos++
				}
				job.setQPos(pos)
				queued = append(queued, job.Snapshot())
			}
		}
	}
	return
}

// LastDoneSnapshot 返回最近一个已结束任务的快照；没有任务时返回 nil。
func (m *Manager) LastDoneSnapshot() interface{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lastDone == nil {
		return nil
	}
	return m.lastDone.Snapshot()
}

func (m *Manager) Get(id string) *Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.Jobs[id]
}

// ---------------- 扫描任务 ----------------
