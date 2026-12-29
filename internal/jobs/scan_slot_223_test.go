package jobs_test

import (
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/jobruntime"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
)

func occupyScanSlotExternally(t *testing.T, owner string) uint64 {
	t.Helper()
	token, ok := jobs.ClaimScanSlot(owner)
	if !ok {
		t.Fatal("测试前置：扫描槽位应空闲")
	}
	t.Cleanup(func() { jobs.ReleaseScanSlot(owner, token) })
	return token
}

func TestStartScanRefusesWhenSlotIsBusy(t *testing.T) {
	occupyScanSlotExternally(t, "other")
	if j := jobs.Default.StartScan(false, "测试扫描", "std"); j != nil {
		t.Fatalf("扫描槽位已占用时 jobs.StartScan 应返回 nil，got=%v", j)
	}
}

// cue 任务会原地写标签、os.Rename 改名：若 cue 目录在 music_dirs 内，watcher
// 的增量扫描可能扫到中间态。它必须和扫描共用槽位，槽位被占时直接拒绝，且
// 不能把 cueJobRunning 卡死在 true（否则之后所有 cue 任务都起不来）。
func TestCueJobsRefuseWhenScanSlotBusy(t *testing.T) {
	token := occupyScanSlotExternally(t, "other")
	if j := jobs.Default.StartCueSplit("x.cue", "x.flac", t.TempDir(), false); j != nil {
		t.Fatalf("扫描槽位已占用时 CUE 分割应返回 nil，got=%v", j)
	}
	if j := jobs.Default.StartCueTag("x.cue"); j != nil {
		t.Fatalf("扫描槽位已占用时 CUE 补标签应返回 nil，got=%v", j)
	}

	// 失败路径必须把 cue 互斥让出来：槽位空出后应能正常启动。
	jobs.ReleaseScanSlot("other", token)
	j := jobs.Default.StartCueTag("x.cue")
	if j == nil {
		t.Fatal("槽位空出后 CUE 任务应能启动")
	}
	// 等这个真实任务收尾再结束用例：它在后台 goroutine 里释放槽位，
	// 不等的话释放动作会落到下一个用例，把别人刚持有的槽位清掉（-race 下必现）。
	deadline := time.Now().Add(10 * time.Second)
	for {
		switch j.GetStatus() {
		case "done", "error", "cancelled":
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("CUE 任务未在 10 秒内收尾：status=%s", j.GetStatus())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestQueuedScanCancelReleasesSlot(t *testing.T) {
	oldDefault := jobs.Default
	m := &jobs.Manager{Jobs: map[string]*jobs.Job{}, Running: map[string]*jobs.Job{}}
	jobs.Default = m
	t.Cleanup(func() { jobs.Default = oldDefault })
	for _, id := range []string{"b1", "b2", "b3"} {
		m.Running[id] = &jobs.Job{ID: id, JobState: jobruntime.JobState{Status: "running"}}
	}

	j := jobs.Default.StartScan(false, "排队扫描", "std")
	if j == nil {
		t.Fatal("空槽位时应创建扫描任务")
	}
	if j.GetStatus() != "queued" {
		t.Fatalf("并发槽已满时任务应排队，实际 %q", j.GetStatus())
	}
	if !j.RequestCancel() {
		t.Fatal("queued scan should accept cancel")
	}
	if jobs.ScanSlotHeld() {
		t.Fatal("取消排队中的扫描后必须释放扫描槽位")
	}
}

func TestSubmitDoesNotReviveCancelledScan(t *testing.T) {
	j := &jobs.Job{ID: "cancelled-submit", Kind: "scan", JobState: jobruntime.JobState{Status: "queued"}}
	if !j.RequestCancel() {
		t.Fatal("queued scan should accept cancel")
	}
	// 模拟取消释放槽位后，另一个扫描已经成为槽位所有者。
	occupyScanSlotExternally(t, "next-scan")
	m := &jobs.Manager{Jobs: map[string]*jobs.Job{}, Running: map[string]*jobs.Job{}}
	ran := make(chan struct{})
	m.Submit(j, func(*jobs.Job) {
		close(ran)
	})
	if j.GetStatus() != "cancelled" || len(m.Running) != 0 || m.Queue.Len() != 0 {
		t.Fatalf("已取消任务被重新提交：status=%s running=%d queued=%d", j.GetStatus(), len(m.Running), m.Queue.Len())
	}
	if !jobs.ScanSlotHeld() {
		t.Fatal("已取消任务不得释放其他扫描的槽位")
	}
	select {
	case <-ran:
		t.Fatal("已取消任务函数不得执行")
	default:
	}
}

func TestExecKeepsCompletedStatusAfterCancel(t *testing.T) {
	oldJM := jobs.Default
	m := &jobs.Manager{Jobs: map[string]*jobs.Job{}, Running: map[string]*jobs.Job{}}
	jobs.Default = m
	t.Cleanup(func() { jobs.Default = oldJM })

	j := &jobs.Job{ID: "cancelled-exec", Kind: "fix", JobState: jobruntime.JobState{Status: "running"}}
	if !j.RequestCancel() {
		t.Fatal("running job should accept cancel")
	}
	// Run 已经把结果写完并落了 done：收尾不能再把已完成的终态覆盖成
	// cancelled，否则文件已改、任务却不记账，下一轮会重跑。
	j.Run = jobs.TaskFunc(func(j *jobs.Job) { j.SetStatus("done") })
	m.Exec(j)
	if got := j.GetStatus(); got != "done" {
		t.Fatalf("任务已完成并落 done 后收尾状态 = %s，应为 done", got)
	}
}
