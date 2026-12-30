package jobs

import "testing"

// Job.Logf 必须把任务 ID 透传给任务级持久日志钩子；否则并发/重启后持久日志
// 里的 WARN/ERROR 行只能靠时间猜归属。
func TestJobLogfPassesJobID(t *testing.T) {
	oldHook := jobLogf
	defer func() { jobLogf = oldHook }()

	var gotID, gotLevel, gotMsg string
	jobLogf = func(jobID, level, msg string) {
		gotID, gotLevel, gotMsg = jobID, level, msg
	}
	j := newTestJob()
	j.Logf("warn", "磁盘已满")
	if gotID != "j1" || gotLevel != "WARN" || gotMsg != "磁盘已满" {
		t.Fatalf("jobLogf 收到 id=%q level=%q msg=%q，期望 j1/WARN/磁盘已满", gotID, gotLevel, gotMsg)
	}
}
