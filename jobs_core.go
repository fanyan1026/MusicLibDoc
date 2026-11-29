package main

import (
	"context"
	"fmt"
	"math/rand"
	"strings"
	"sync"
	"time"
)

func (j *Job) Logf(level, msg string) {
	j.mu.Lock()
	j.Logs = append(j.Logs, Obj{
		"t": time.Now().Format("15:04:05"),
		"l": strings.ToLower(level),
		"m": msg,
	})
	if len(j.Logs) > 400 {
		j.Logs = j.Logs[len(j.Logs)-400:]
	}
	j.mu.Unlock()
	logf(strings.ToUpper(level), msg)
}

func (j *Job) getStatus() string {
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
	j.Stage = stage
	if msg != "" {
		j.Message = msg
	}
	j.mu.Unlock()
}

// SetStatus / SetSummary / SetTotal 给任务字段加锁，避免轮询时读到半写状态的字符串/指针。
func (j *Job) SetStatus(s string) {
	j.mu.Lock()
	j.Status = s
	j.mu.Unlock()
}

func (j *Job) SetSummary(sum Obj) {
	j.mu.Lock()
	j.Summary = sum
	j.mu.Unlock()
}

func (j *Job) SetTotal(n int) {
	j.mu.Lock()
	j.Total = n
	j.mu.Unlock()
}

func (j *Job) Tick(progress int, msg string) {
	j.mu.Lock()
	j.Progress = progress
	if msg != "" {
		j.Message = msg
	}
	j.mu.Unlock()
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
		jm.dropQueued(j.ID)
		j.releaseQueuedSlots()
	}
	return true
}

func (j *Job) releaseQueuedSlots() {
	if j.holdsScanSlot.Load() || j.Kind == "scan" {
		scanJobBusy.Store(false)
	}
	if j.holdsAutoSlot.Load() {
		autoJobBusy.Store(false)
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

func (j *Job) snapshot() Obj {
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
	out := Obj{
		"id": j.ID, "title": j.Title, "kind": j.Kind, "status": j.Status,
		"stage": j.Stage, "progress": j.Progress, "total": j.Total,
		"elapsed": elapsed, "message": j.Message, "logs": logs,
		"summary": j.Summary,
	}
	if j.Status == "queued" {
		out["queue_pos"] = j.QPos
	}
	return out
}

type jobManager struct {
	mu       sync.Mutex
	jobs     map[string]*Job
	order    []string
	running  map[string]*Job
	queue    []*Job
	maxPar   int
	lastDone *Job
}

var jm = &jobManager{jobs: map[string]*Job{}, running: map[string]*Job{}, maxPar: 3}

// jobMaxParallel 读配置里的 jobs.max_parallel（1~8），与 1.8.38 取值一致。
func jobMaxParallel() int {
	cfg := loadConfig()
	n := 3
	if j, ok := cfg["jobs"].(Obj); ok {
		n = int(numOr(j["max_parallel"], 3))
	}
	if n < 1 {
		n = 1
	}
	if n > 8 {
		n = 8
	}
	return n
}

func newJob(title, kind string) *Job {
	// Go 1.20+ 的全局 math/rand 已自动随机播种，rand.Seed 已被弃用；
	// ID 直接用完整纳秒时间戳，同一毫秒内连开多个任务也不会撞号。
	ctx, stop := context.WithCancel(context.Background())
	id := fmt.Sprintf("j%d%04d", time.Now().UnixNano(), rand.Intn(9999))
	j := &Job{ID: id, Title: title, Kind: kind, Status: "queued", Started: time.Now(),
		Logs: []Obj{}, Summary: Obj{}, ctx: ctx, stop: stop}
	// 任务一进入任务表就可能被列表接口看到并立即取消；槽位归属必须在
	// 暴露指针之前写好，否则排队扫描/全自动在极短窗口内被取消时，
	// RequestCancel 会看到 false 而漏放槽位，之后所有扫描/自动都被 409 卡住。
	switch kind {
	case "scan":
		j.holdsScanSlot.Store(true)
	case "auto":
		j.holdsAutoSlot.Store(true)
		j.holdsScanSlot.Store(true)
	}
	jm.mu.Lock()
	jm.jobs[id] = j
	jm.order = append(jm.order, id)
	if len(jm.order) > 60 {
		// 只淘汰已经结束的任务。排队/运行中的任务即使超过 60 条也不能从
		// order 摘掉，否则 list()/activeByKind() 看不到它，但它仍会在队列里
		// 执行，形成“隐形任务”并让扫描/自动互斥漏判。
		keep := make([]string, 0, len(jm.order))
		remove := len(jm.order) - 60
		for _, oid := range jm.order {
			old := jm.jobs[oid]
			if old == nil {
				continue
			}
			if remove > 0 {
				switch old.getStatus() {
				case "done", "error", "cancelled":
					delete(jm.jobs, oid)
					remove--
					continue
				}
			}
			keep = append(keep, oid)
		}
		jm.order = keep
	}
	jm.mu.Unlock()
	return j
}

func (m *jobManager) submit(j *Job, fn func(j *Job)) *Job {
	j.run = fn
	m.mu.Lock()
	m.maxPar = jobMaxParallel()
	if len(m.running) < m.maxPar {
		m.running[j.ID] = j
		j.SetStatus("running")
		m.mu.Unlock()
		go m.exec(j)
		return j
	}
	j.SetStatus("queued")
	m.queue = append(m.queue, j)
	m.mu.Unlock()
	return j
}

func (m *jobManager) exec(j *Job) {
	defer func() {
		if r := recover(); r != nil {
			j.Logf("error", fmt.Sprintf("任务异常：%v", r))
			j.SetStatus("error")
		}
		j.mu.Lock()
		j.Ended = time.Now()
		if j.cancel && (j.Status == "running" || j.Status == "cancelling") {
			j.Status = "cancelled"
		}
		j.mu.Unlock()
		// 任务结束后释放取消上下文，避免悬挂的 context 与注册表条目。
		if j.stop != nil {
			j.stop()
		}
		jm.mu.Lock()
		delete(jm.running, j.ID)
		jm.lastDone = j
		var next *Job
		if len(jm.queue) > 0 {
			for i, q := range jm.queue {
				// claimRunning 与 RequestCancel 共用 q.mu，取消不会 resurrect。
				if !q.claimRunning() {
					continue
				}
				next = q
				jm.queue = append(jm.queue[:i], jm.queue[i+1:]...)
				jm.running[next.ID] = next
				break
			}
		}
		jm.mu.Unlock()
		if j.Kind == "download" || j.Kind == "auto" {
			go sendJobNotification(j.snapshot())
		}
		if next != nil {
			go jm.exec(next)
		}
	}()
	j.run(j)
}

// activeByKind 返回同类任务里正在运行 / 排队 / 取消中的一个。
// 连续点「扫描」时用它挡住重复任务：全量扫描本身很重，堆叠只会互相拖慢。
func (m *jobManager) activeByKind(kind string) *Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, id := range m.order {
		j := m.jobs[id]
		if j == nil || j.Kind != kind {
			continue
		}
		switch j.getStatus() {
		case "running", "cancelling", "queued":
			return j
		}
	}
	return nil
}

// dropQueued 在取消排队任务时把它从待执行队列移除。调用方必须已经释放
// Job.mu，避免与 exec 里「jm.mu -> claimRunning 的 Job.mu」形成反向锁序。
func (m *jobManager) dropQueued(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, q := range m.queue {
		if q.ID == id {
			m.queue = append(m.queue[:i], m.queue[i+1:]...)
			return
		}
	}
}

func (m *jobManager) list() (running []Obj, queued []Obj) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, j := range m.order {
		job := m.jobs[j]
		if job == nil {
			continue
		}
		st := job.getStatus()
		if st == "running" || st == "cancelling" {
			running = append(running, job.snapshot())
		} else if st == "queued" || st == "cancelled" {
			if st == "queued" {
				pos := 1
				for _, q := range m.queue {
					if q.ID == job.ID {
						break
					}
					pos++
				}
				job.setQPos(pos)
				queued = append(queued, job.snapshot())
			}
		}
	}
	return
}

func (m *jobManager) get(id string) *Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.jobs[id]
}

// ---------------- 扫描任务 ----------------
