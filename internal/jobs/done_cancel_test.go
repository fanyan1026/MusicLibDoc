package jobs

import "testing"

// 任务刚写入 done、还没走 finish 时收到取消请求：收尾必须保留 done，
// 不能把已完成的终态覆盖成 cancelled，否则自动整理不记账、下一轮重跑。
func TestFinalStatusKeepsDoneAfterLateCancel(t *testing.T) {
	j := &Job{JobState: jobState{Status: string(JobRunning)}, ID: "j-done-cancel", Kind: "auto"}
	if !j.RequestCancel() {
		t.Fatal("运行中的任务应接受取消请求")
	}
	j.SetStatus(string(JobDone))
	if got := j.GetStatus(); got != string(JobDone) {
		t.Fatalf("SetStatus(done) 后状态=%q，应为 done", got)
	}
	j.mu.Lock()
	j.finalStatusLocked()
	got := j.Status
	j.mu.Unlock()
	if got != string(JobDone) {
		t.Fatalf("收尾不能把 done 覆盖成 %q", got)
	}
}

// error 终态同样不能被迟到的取消覆盖（既有行为回归）。
func TestFinalStatusKeepsErrorAfterCancel(t *testing.T) {
	j := &Job{JobState: jobState{Status: string(JobRunning)}, ID: "j-error-cancel", Kind: "auto"}
	j.RequestCancel()
	j.SetStatus(string(JobError))
	j.mu.Lock()
	j.finalStatusLocked()
	got := j.Status
	j.mu.Unlock()
	if got != string(JobError) {
		t.Fatalf("收尾不能把 error 覆盖成 %q", got)
	}
}
