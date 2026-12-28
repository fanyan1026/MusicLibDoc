package jobs

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobruntime"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func (j *Job) Logf(level, msg string) {
	j.logf(level, msg, "", nil)
}

// LogC 记一条固定日志：msg 是中文兜底，code 供前端按 @joblog/<code> 本地化。
func (j *Job) LogC(level, msg, code string) {
	j.logf(level, msg, code, nil)
}

// LogP 记一条带参数的日志：msg 是中文兜底，code + params 供前端本地化。
func (j *Job) LogP(level, msg, code string, params model.NoteParams) {
	j.logf(level, msg, code, params)
}

func (j *Job) logf(level, msg, code string, params model.NoteParams) {
	level = strings.ToLower(level)
	// info 日志里的 detail 也可能是正常核对结果，只有错误/告警才把无码
	// detail 解释为内部错误；历史 info 日志继续走旧文案兼容。
	if level == "error" || level == "warn" {
		params = core.EnsureDetailCode(params)
	}
	j.mu.Lock()
	j.lastBeat = time.Now()
	entry := model.JobLog{
		T:       time.Now().Format("15:04:05"),
		L:       level,
		M:       msg,
		LogCode: code,
	}
	if len(params) > 0 {
		entry.LogParams = core.CloneObj(params)
	}
	j.Logs = append(j.Logs, entry)
	j.LogSeq++
	if len(j.Logs) > 400 {
		j.Logs = j.Logs[len(j.Logs)-400:]
	}
	j.mu.Unlock()
	j.renewScanSlotLease()
	JobLogf(j.ID, strings.ToUpper(level), msg)
}

func (j *Job) GetStatus() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.Status
}

// State 返回状态机视图；Status 仍是给 /api/jobs 的字符串字段。
func (j *Job) State() JobState {
	j.mu.Lock()
	defer j.mu.Unlock()
	return JobState(j.Status)
}

// StateEpoch 返回状态迁移代号；异步收尾可用它确认自己看到的不是旧状态。
func (j *Job) StateEpoch() uint64 {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.stateEpoch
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
	j.renewScanSlotLease()
}

// SetStageC 在保留中文 message 兜底的同时记录稳定的消息 code 和参数，
// 前端优先按 code 做本地化。老客户端继续显示中文。
func (j *Job) SetStageC(stage, msg, code string, params model.NoteParams) {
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
	j.renewScanSlotLease()
}

// SetStatus / SetSummary / SetTotal 给任务字段加锁，避免轮询时读到半写状态的字符串/指针。
func (j *Job) SetStatus(s string) {
	j.mu.Lock()
	j.transitionLocked(JobState(s), "set_status")
	j.mu.Unlock()
}

func (j *Job) SetSummary(sum model.NoteParams) {
	// 防御性深拷贝：调用方之后若继续改写自己传入的 map（如复用局部统计对象），
	// 不能与 Snapshot/接口读到的 Summary 产生数据竞争或把已发布摘要改花。
	cloned := model.NoteParams(core.CloneObj(sum))
	j.mu.Lock()
	j.Summary = cloned
	j.mu.Unlock()
}

// AddSummary 在不覆盖已有统计的前提下补一个字段（例如「体检没起来」）。
func (j *Job) AddSummary(key string, val interface{}) {
	j.mu.Lock()
	if j.Summary == nil {
		j.Summary = model.NoteParams{}
	}
	j.Summary[key] = val
	j.mu.Unlock()
}

// AddLiveItem 记录一条运行中结果。匹配任务是长任务，前端靠 /api/jobs 的
// 快照静默刷新列表；这里只保留最近一段，避免快照随专辑数量无限增大。
func (j *Job) AddLiveItem(it model.LiveItem) {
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
	j.renewScanSlotLease()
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
	j.renewScanSlotLease()
}

// TickC 在保留中文进度文案的同时记录稳定的 message code 和参数。进度文案
// 是「固定句式 + 计数」时用这里，别让英文界面只能靠中文原文兜底。
func (j *Job) TickC(progress int, msg, code string, params model.NoteParams) {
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
	j.renewScanSlotLease()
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
	if JobState(j.Status).terminal() {
		j.mu.Unlock()
		return
	}
	j.cancel = true
	j.abortMsg = msg
	j.transitionLocked(JobError, "abort")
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

// stopRequested 合并用户取消与扫描槽位租约失效：写盘/写库循环统一用它判断
// 是否继续，租约被回收后旧 worker 即使刚从阻塞 IO 返回也必须停止后续操作。
func (j *Job) stopRequested() bool {
	j.mu.Lock()
	cancelled := j.cancel
	j.mu.Unlock()
	if cancelled {
		return true
	}
	return !j.scanSlotLeaseValid()
}

func (j *Job) RequestCancel() bool {
	j.mu.Lock()
	if JobState(j.Status).terminal() {
		j.mu.Unlock()
		return false
	}
	j.cancel = true
	// 立刻中断该任务在途的歌词源 HTTP 请求，不必等满 8 秒客户端超时。
	if j.stop != nil {
		j.stop()
	}
	wasQueued := j.Status == string(JobQueued)
	owner := j.owner
	if wasQueued {
		j.transitionLocked(JobCancelled, "cancel_queued")
		j.Run = nil // 排队任务不会走 Exec/finish，取消时立刻摘掉闭包，避免钉住大对象
	} else if j.Status == string(JobRunning) {
		// 运行中的任务立即进入 cancelling，前端和后续监控都能看到取消已受理；
		// 真正落 cancelled 仍等 worker 收尾（finish）。
		j.transitionLocked(JobCancelling, "cancel_running")
	}
	j.mu.Unlock()
	if wasQueued {
		// 取消的任务必须从队列里移除。原先只改状态，claimRunning 永远失败，
		// 队列里的取消任务会一直积压，并把后面任务的 queue_pos 虚增。
		if owner == nil {
			owner = Default
		}
		owner.DropQueued(j.ID)
		j.ReleaseQueuedSlots()
	}
	return true
}

func (j *Job) tracks() library.TrackRepository {
	if j != nil && j.owner != nil {
		return j.owner.repo()
	}
	return library.Tracks
}

func (j *Job) ReleaseQueuedSlots() {
	if !j.slotsReleased.CompareAndSwap(false, true) {
		return
	}
	ownsSlots := true
	if j.HoldsScanSlot.Load() || j.Kind == "scan" {
		if j.releaseScanSlotLease() {
			ScanJobBusy.Store(false)
		} else {
			// 扫描租约已被回收或已归新持有者：说明本任务已被 fencing 掉，
			// 不能再用迟到的收尾去清掉新任务的辅助槽位。
			ownsSlots = false
		}
	}
	if !ownsSlots {
		return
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
	if j.HoldsLosslessSlot.Load() {
		j.releaseLosslessLease()
	}
}

// claimRunning 在任务自己的锁内完成「检查是否已取消 + 置为 running」，
// 避免上一任务结束时调度器把刚取消的排队任务复活成 running。
func (j *Job) claimRunning() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.Status != string(JobQueued) {
		return false
	}
	return j.transitionLocked(JobRunning, "claim_running")
}

func (j *Job) Snapshot() model.JobSnapshot {
	return j.snapshot(0)
}

// SnapshotAfter 只返回 seq > after 的事件，供客户端增量拉取，避免每秒轮询
// 重复传输整段事件流；after <= 0 等价于 Snapshot。
func (j *Job) SnapshotAfter(after int) model.JobSnapshot {
	return j.snapshot(after)
}

func (j *Job) snapshot(after int) model.JobSnapshot {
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
	logs := make([]model.JobLog, 0, len(j.Logs))
	logs = append(logs, j.Logs...)
	live := make([]model.LiveItem, 0, len(j.LiveItems))
	live = append(live, j.LiveItems...)
	events := make([]model.JobEvent, 0, len(j.Events))
	for _, ev := range j.Events {
		if after > 0 && ev.Seq <= after {
			continue
		}
		events = append(events, ev)
	}
	// summary 必须深拷贝：AddSummary 会在任务锁外原地写这个 map，
	// 而 /api/jobs 每秒都在把快照序列化成 JSON。共享 map 会触发
	// "concurrent map read and map write" 这种 fatal error（进程直接退出）。
	out := model.JobSnapshot{
		ID: j.ID, Title: j.Title, Kind: j.Kind, Status: j.Status,
		Stage: j.Stage, Progress: j.Progress, Total: j.Total,
		Elapsed: elapsed, Message: j.Message, Logs: logs,
		Summary: model.NoteParams(core.CloneObj(j.Summary)), LiveItems: live,
		Events: events, EventSeq: j.EventSeq, LogSeq: j.LogSeq,
	}
	if j.MessageCode != "" {
		out.MessageCode = j.MessageCode
		if len(j.MessageParams) > 0 {
			out.MessageParams = model.NoteParams(core.CloneObj(j.MessageParams))
		}
	}
	if j.TitleCode != "" {
		out.TitleCode = j.TitleCode
		if len(j.TitleParams) > 0 {
			out.TitleParams = model.NoteParams(core.CloneObj(j.TitleParams))
		}
	}
	if j.Status == "queued" {
		pos := j.QPos
		out.QueuePos = &pos
	}
	// 扫描类任务把「这次是不是全量」暴露给前端：被取消后点「继续」必须沿用同一个
	// full 标志，否则扫描断点的指纹对不上（指纹里含 full），会退化成从头扫一遍。
	// 只暴露一个布尔，不带 Request 里的目录等参数。
	if j.Kind == "scan" || j.Kind == "auto" {
		full, _ := j.Request["full"].(bool)
		out.Full = &full
	}
	return out
}

// Logf 由 bootstrap 注入，jobs 包不直接依赖 main 的日志实现。
var Logf = func(level, msg string) {}

// JobLogf 负责把任务 ID 带进持久运行日志；bootstrap 注入 store.LogfJob。
// 未注入时回退到 Logf，保持测试和独立调用方的旧钩子行为。
var JobLogf = func(jobID, level, msg string) {
	Logf(level, msg)
}

// JobState 是任务状态机的状态。Status 仍用 string 保存，避免改变 /api/jobs
// 的 JSON 契约；所有内部迁移都必须经过 transitionLocked。
type JobState string

const (
	JobQueued     JobState = "queued"
	JobRunning    JobState = "running"
	JobCancelling JobState = "cancelling"
	JobDone       JobState = "done"
	JobError      JobState = "error"
	JobCancelled  JobState = "cancelled"
)

func (s JobState) terminal() bool {
	return s == JobDone || s == JobError || s == JobCancelled
}

// canTransition 只描述运行期状态。finalStatusLocked 是收尾的最终裁决，
// 允许在 running/cancelling 时按取消/异常落终态，但不会覆盖已落地的终态
// （例如保存失败写入的 error 不能被随后收尾的 cancel 标志改成 cancelled）。
func canTransition(from, to JobState) bool {
	switch from {
	case "", JobQueued:
		return to == JobRunning || to == JobDone || to == JobCancelled || to == JobError
	case JobRunning:
		return to == JobCancelling || to == JobDone || to == JobError || to == JobCancelled
	case JobCancelling:
		return to == JobDone || to == JobError || to == JobCancelled
	case JobDone, JobError, JobCancelled:
		return false
	default:
		// 兼容旧库/外部手工构造的未知状态：首次写入放行，后续仍按终态处理。
		return true
	}
}

// transitionLocked 执行一次状态迁移并递增 stateEpoch。终态迁移返回 false，
// 迟到 worker 的 SetStatus("done") 不会把已取消的任务重新写成成功。
// 调用方必须持有 j.mu。
func (j *Job) transitionLocked(to JobState, reason string) bool {
	from := JobState(j.Status)
	if from == to {
		return true
	}
	if !canTransition(from, to) {
		JobLogf(j.ID, "WARN", "Rejected job state transition "+string(from)+" -> "+string(to)+" ("+reason+")")
		return false
	}
	j.Status = string(to)
	j.stateEpoch++
	return true
}

type Job struct {
	ID    string
	Title string
	// TitleCode / TitleParams 是 Title 的结构化版本：标题里带计数（「自动刮削
	// （N 首）」）时前端按 @job/<code> 翻译，不再依赖中文原文查表。
	TitleCode   string
	TitleParams model.NoteParams
	Kind        string
	// SuppressNotify 为 true 时任务收尾不单独发通知（实时监控分批任务由
	// 外层汇总发一条）。只在创建期写入，收尾只读。
	SuppressNotify bool
	Status         string // queued / running / cancelling / done / error / cancelled
	// stateEpoch 每次合法状态迁移递增，供异步收尾识别自己看到的是哪一轮状态。
	stateEpoch uint64
	// scanLease 是共享扫描槽位的 fencing token；0 表示旧路径/测试 Job。
	scanLease uint64
	Stage     string
	Message   string
	// MessageCode / MessageParams 是 Message 的结构化版本，供前端本地化。
	MessageCode   string
	MessageParams model.NoteParams
	Progress      int
	Total         int
	Logs          []model.JobLog
	// LiveItems 保存匹配任务最近命中的专辑摘要，供前端在任务运行中静默刷新列表。
	// 只保留最近若干条，完整结果仍在任务结束后的 Summary / 曲库刷新里。
	LiveItems []model.LiveItem
	// Events / EventSeq 是任务的结构化事件流：逐项结果（done/skipped/failed）
	// 与少量阶段级汇总，seq 单调递增供客户端按 ?after=N 增量拉取。
	// 只保留最近 maxJobEvents 条，完整结果仍在 Summary 里。
	Events   []model.JobEvent
	EventSeq int
	// LogSeq 每次追加日志递增，供前端判断运行中任务快照是否有新日志。
	LogSeq  int
	Summary model.NoteParams
	// Request 保存启动任务时的原始请求字段，供“继续/只重试失败项”复用同样的
	// 动作与选项。不放进 Snapshot，避免把内部参数和路径暴露给前端日志。
	Request  RequestParams
	Started  time.Time
	Ended    time.Time
	QPos     int
	mu       sync.Mutex
	cancel   bool
	lastBeat time.Time
	abortMsg string
	// finishOnce 保证看门狗与正常结束只有一方做清理/调度下一任务。
	finishOnce sync.Once
	finished   atomic.Bool
	// finishCh 在任务收尾时关闭，看门狗用它立即退出，不必等下一个 30 秒 tick。
	// 测试手工构造的 Job 可能为 nil，看门狗仍需兼容（退回轮询 finished）。
	finishCh chan struct{}
	// 任务是否持有全自动/扫描槽位；排队任务被取消时需要据此释放，避免误清
	// 别的任务持有的槽位。NewJob 会先把指针放进任务表，列表接口可能立刻
	// 暴露 ID 并触发取消，因此这两个标记必须用原子读写，不能是裸 bool。
	HoldsAutoSlot     atomic.Bool
	HoldsScanSlot     atomic.Bool
	HoldsDownloadSlot atomic.Bool
	HoldsFixSlot      atomic.Bool
	// CUE 与地区识别有各自独立的运行标志（不是槽位），排队期间被取消也必须在
	// ReleaseQueuedSlots 里一并释放，否则同类功能会一直 409 到重启。
	HoldsCueSlot    atomic.Bool
	HoldsRegionSlot atomic.Bool
	// HoldsLosslessSlot 对应「真假无损检测」：它只读音频、只写曲目上的判定字段，
	// 但会把整库文件过一遍 IO，同时持有扫描槽位，避免扫描在它写库期间重建记录。
	HoldsLosslessSlot atomic.Bool
	// losslessLease 是本任务持有的无损检测槽位凭证；须在暴露任务前写入，释放时按
	// token 校验，防止迟到收尾清掉后来者刚获得的槽位。由 j.mu 保护。
	losslessLease jobruntime.Lease
	slotsReleased atomic.Bool
	// owner 是提交该任务的 Manager，收尾时按它释放槽位、调度下一任务。
	// 不能靠包级 Default：测试与多实例场景会把 Default 整个换掉，异步 finish
	// 再去读 Default 就是数据竞争（go test -race 会在 cleanup 处报冲突）。
	owner *Manager
	// ctx / stop 让任务可以中断在途的歌词源 HTTP 请求；stop 在取消或结束时调用。
	ctx  context.Context
	stop context.CancelFunc
	Run  func(j *Job)
}

// Context 返回该任务的取消上下文；任务内发起的网络请求据此及时退出。
func (j *Job) Context() context.Context {
	if j.ctx == nil {
		return context.Background()
	}
	return j.ctx
}

// setRun / getRun / clearRun 统一管理任务闭包的读写。闭包会捕获整个任务
// 上下文（扫描任务里是启动快照 + 新曲库的整份深拷贝），结束后必须由
// Manager.finish 调 clearRun 摘掉，否则历史任务表会一直钉住这些大对象。
func (j *Job) setRun(fn func(j *Job)) {
	j.mu.Lock()
	j.Run = fn
	j.mu.Unlock()
}

func (j *Job) getRun() func(j *Job) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.Run
}

// finalStatusLocked 按取消/异常落终态，调用方必须已持有 j.mu。
func (j *Job) finalStatusLocked() {
	before := JobState(j.Status)
	if before == JobError {
		// 任务在执行中可能已因保存失败等写入明确 error 终态，不能被随后收尾时
		// 的 cancel 标志覆盖成 cancelled。
		return
	}
	if before == JobDone {
		// 任务已写入 done 后，收尾窗口内的取消请求不能让终态回退成 cancelled：
		// 结果已经产出，若被改成 cancelled，自动整理会不记账并在下一轮重跑。
		return
	}
	switch {
	case j.abortMsg != "":
		j.Status = string(JobError)
	case j.cancel:
		j.Status = string(JobCancelled)
	}
	if JobState(j.Status) != before {
		j.stateEpoch++
	}
}

// HasActiveJobs 报告任务管理器里是否还有排队中、运行中或正在取消的任务。
// 元数据解析/校验等任务不占用全局 busy 标志，优雅退出必须以这里的状态兜底，
// 否则只有这类任务时 waitJobsIdle 会立即返回并中断写库。
func (m *Manager) HasActiveJobs() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	jobs := make([]*Job, 0, len(m.Order)+len(m.Queue))
	for _, id := range m.Order {
		if j := m.Jobs[id]; j != nil {
			jobs = append(jobs, j)
		}
	}
	jobs = append(jobs, m.Queue...)
	m.mu.Unlock()
	for _, j := range jobs {
		switch JobState(j.GetStatus()) {
		case JobQueued, JobRunning, JobCancelling:
			return true
		}
	}
	return false
}
