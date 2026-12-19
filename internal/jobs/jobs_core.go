package jobs

import (
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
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
	if j.HoldsLosslessSlot.Load() {
		losslessJobRunning.Store(false)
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
	return j.snapshot(0)
}

// SnapshotAfter 只返回 seq > after 的事件，供客户端增量拉取，避免每秒轮询
// 重复传输整段事件流；after <= 0 等价于 Snapshot。
func (j *Job) SnapshotAfter(after int) core.Obj {
	return j.snapshot(after)
}

func (j *Job) snapshot(after int) core.Obj {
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
	events := make([]interface{}, 0, len(j.Events))
	for _, ev := range j.Events {
		if after > 0 && int(core.NumOr(ev["seq"], 0)) <= after {
			continue
		}
		events = append(events, ev)
	}
	// summary 必须深拷贝：AddSummary 会在任务锁外原地写这个 map，
	// 而 /api/jobs 每秒都在把快照序列化成 JSON。共享 map 会触发
	// "concurrent map read and map write" 这种 fatal error（进程直接退出）。
	out := core.Obj{
		"id": j.ID, "title": j.Title, "kind": j.Kind, "status": j.Status,
		"stage": j.Stage, "progress": j.Progress, "total": j.Total,
		"elapsed": elapsed, "message": j.Message, "logs": logs,
		"summary": core.CloneObj(j.Summary), "live_items": live,
		"events": events, "event_seq": j.EventSeq,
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
	// 扫描类任务把「这次是不是全量」暴露给前端：被取消后点「继续」必须沿用同一个
	// full 标志，否则扫描断点的指纹对不上（指纹里含 full），会退化成从头扫一遍。
	// 只暴露一个布尔，不带 Request 里的目录等参数。
	if j.Kind == "scan" || j.Kind == "auto" {
		full, _ := j.Request["full"].(bool)
		out["full"] = full
	}
	return out
}
