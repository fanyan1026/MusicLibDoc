package jobs

import (
	"testing"
)

// blockedTaskContext 只实现 blockedFixTask 会用到的上报方法，证明任务核心逻辑
// 不依赖 *Job 的其他字段。
type blockedTaskContext struct {
	TaskContext
	status string
	code   string
	msg    string
}

func (f *blockedTaskContext) SetStatus(s string) { f.status = s }
func (f *blockedTaskContext) LogC(level, msg, code string) {
	f.msg = msg
	f.code = code
}

func TestBlockedFixTaskDependsOnlyOnTaskContext(t *testing.T) {
	fake := &blockedTaskContext{}
	blockedFixTask{msg: "没有指定范围", code: "fix_no_scope"}.run(fake)
	if fake.status != "error" || fake.code != "fix_no_scope" || fake.msg != "没有指定范围" {
		t.Fatalf("blockedFixTask 上报不符: %+v", fake)
	}
}

func TestJobImplementsTaskContextAccessors(t *testing.T) {
	m := NewManager()
	j := m.NewJob("任务标题", "blocked")
	if j.JobID() != j.ID || j.JobTitle() != "任务标题" {
		t.Fatalf("JobID/JobTitle 与 Job 字段不一致: id=%q title=%q", j.JobID(), j.JobTitle())
	}
	if j.StopRequested() {
		t.Fatal("新任务不应处于停止请求状态")
	}
	j.RequestCancel()
	if !j.StopRequested() {
		t.Fatal("取消后 StopRequested 应为 true")
	}
}

type recordingScheduler struct {
	got  Task
	seen bool
}

func (s *recordingScheduler) SubmitTask(_ *Job, task Task) *Job {
	s.got = task
	s.seen = true
	return nil
}

func TestScheduleTaskUsesSchedulerSeam(t *testing.T) {
	s := &recordingScheduler{}
	task := blockedFixTask{msg: "m", code: "c"}
	if got := scheduleTask(s, nil, task); got != nil {
		t.Fatalf("应返回调度器结果，实际 %v", got)
	}
	if !s.seen || s.got == nil {
		t.Fatal("scheduleTask 应通过 Scheduler.SubmitTask 提交任务")
	}
}
