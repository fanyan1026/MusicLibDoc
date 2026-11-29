package main

// 任务队列：扫描 / 修复 / 下载 / 核对 / 全自动。
// 前端靠 /api/jobs 轮询进度，所以字段（status/stage/progress/total/logs/summary）要与前端对齐。

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

type Job struct {
	ID       string
	Title    string
	Kind     string
	Status   string // queued / running / cancelling / done / error / cancelled
	Stage    string
	Message  string
	Progress int
	Total    int
	Logs     []Obj
	Summary  Obj
	Started  time.Time
	Ended    time.Time
	QPos     int
	mu       sync.Mutex
	cancel   bool
	// 任务是否持有全自动/扫描槽位；排队任务被取消时需要据此释放，避免误清
	// 别的任务持有的槽位。newJob 会先把指针放进任务表，列表接口可能立刻
	// 暴露 ID 并触发取消，因此这两个标记必须用原子读写，不能是裸 bool。
	holdsAutoSlot atomic.Bool
	holdsScanSlot atomic.Bool
	// ctx / stop 让任务可以中断在途的歌词源 HTTP 请求；stop 在取消或结束时调用。
	ctx  context.Context
	stop context.CancelFunc
	run  func(j *Job)
}

// Context 返回该任务的取消上下文；任务内发起的网络请求据此及时退出。
func (j *Job) Context() context.Context {
	if j.ctx == nil {
		return context.Background()
	}
	return j.ctx
}
