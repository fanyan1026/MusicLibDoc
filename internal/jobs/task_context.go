package jobs

// 任务族与调度器之间的窄接口：
//   - TaskContext 收口任务运行期的上下文、取消状态、进度/阶段/日志/摘要/事件上报，
//     由 *Job 实现；任务族核心逻辑只接收 TaskContext，不直接读写 *Job 字段。
//   - Scheduler 收口任务提交入口，由 *Manager 实现；任务启动代码提交任务时只依赖
//     该接口，不直接操作 Manager 队列与槽位内部状态。
//
// 约定：任务族仍留在 internal/jobs，不因为接口收口而搬包；迁移中的任务保留
// Run(*Job) 作为调度器适配入口，核心逻辑下沉到只依赖 TaskContext 的 run 方法。
// 新增任务族优先采用该写法，且不要再把调度/队列逻辑写进 jobs_manager.go。

import (
	"context"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// TaskContext 是任务族核心逻辑所需的最小任务状态与上报面。
type TaskContext interface {
	JobID() string
	JobTitle() string
	Context() context.Context
	Cancelled() bool
	StopRequested() bool

	Logf(level, msg string)
	LogC(level, msg, code string)
	LogP(level, msg, code string, params model.NoteParams)

	SetStage(stage, msg string)
	SetStageC(stage, msg, code string, params model.NoteParams)
	SetStatus(s string)
	SetSummary(sum model.NoteParams)
	AddSummary(key string, val any)
	AddLiveItem(it model.LiveItem)

	SetTotal(n int)
	Tick(progress int, msg string)
	TickC(progress int, msg, code string, params model.NoteParams)

	EmitEvent(kind, code, msg string, params model.NoteParams)
	EmitItem(kind string, row model.NoteParams)
}

// Scheduler 是任务族提交子任务的最小入口；实现由 *Manager 提供。
type Scheduler interface {
	SubmitTask(j *Job, task Task) *Job
}

var (
	_ TaskContext = (*Job)(nil)
	_ Scheduler   = (*Manager)(nil)
)

// JobID 返回任务 ID，供 TaskContext 消费者识别当前任务。
func (j *Job) JobID() string { return j.ID }

// JobTitle 返回任务标题。
func (j *Job) JobTitle() string { return j.Title }

// StopRequested 是 stopRequested 的公开只读入口：同时覆盖用户取消与扫描槽位
// 租约失效，任务族核心逻辑通过 TaskContext 使用它而不直接访问 Job 内部状态。
func (j *Job) StopRequested() bool { return j.stopRequested() }

// scheduleTask 通过窄接口提交任务，供启动代码只依赖 Scheduler。
func scheduleTask(s Scheduler, j *Job, task Task) *Job {
	return s.SubmitTask(j, task)
}
