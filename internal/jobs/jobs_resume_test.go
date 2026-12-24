package jobs

import (
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// errCode 取领域错误码，便于断言；不是 AppError 时返回空串。
func errCode(err error) string {
	if e, ok := core.AppErrorOf(err); ok {
		return e.Code
	}
	return ""
}

// 「继续扫描」必须沿用原任务的 full：这里从真实入口起一次全量扫描，
// 结束后用 ResumeJob 续跑，验证新任务仍是全量（否则断点指纹对不上）。
func TestResumeJobReplaysScanRequest(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	writeTestFile(t, filepath.Join(root, "album", "01 - 晴天.flac"), "not-audio")

	first := Default.StartScan(true, "扫描曲库", "std")
	if first == nil {
		t.Fatal("空闲时应当能启动扫描")
	}
	if status := waitJobEnd(t, first); status != "done" {
		t.Fatalf("首次扫描应正常结束，实际 %q", status)
	}
	freeScanSlot(t)

	again, err := Default.ResumeJob(first.ID)
	if err != nil {
		t.Fatalf("扫描任务应能继续：%v", err)
	}
	if snap := again.Snapshot(); snap.Full == nil || !*snap.Full {
		t.Fatalf("继续全量扫描应沿用 full=true，实际 %#v", snap.Full)
	}
	if again.Title != first.Title {
		t.Fatalf("继续的任务应沿用原标题 %q，实际 %q", first.Title, again.Title)
	}
	waitJobEnd(t, again)
	freeScanSlot(t)
}

func TestResumeJobReplaysScanForce(t *testing.T) {
	root := t.TempDir()
	runBodyEnv(t, root)
	writeTestFile(t, filepath.Join(root, "album", "01 - 晴天.flac"), "not-audio")

	first := Default.StartScanWithForce(false, true, "扫描曲库", "std")
	if first == nil {
		t.Fatal("空闲时应当能启动扫描")
	}
	if status := waitJobEnd(t, first); status != "done" {
		t.Fatalf("首次扫描应正常结束，实际 %q", status)
	}
	freeScanSlot(t)

	again, err := Default.ResumeJob(first.ID)
	if err != nil {
		t.Fatalf("扫描任务应能继续：%v", err)
	}
	if status := waitJobEnd(t, again); status != "done" {
		t.Fatalf("续跑扫描应正常结束，实际 %q", status)
	}
	freeScanSlot(t)
	if force, _ := again.Request["force"].(bool); !force {
		t.Fatalf("继续扫描应沿用 force=true，实际 %#v", again.Request)
	}
}

// 未结束的任务不能继续，否则会同时跑两份同样的扫描。
func TestResumeJobRejectsRunningJob(t *testing.T) {
	newTestManager(t)
	j := Default.NewJob("扫描曲库", "scan")
	j.SetStatus("running")
	Default.mu.Lock()
	Default.Jobs[j.ID] = j
	Default.mu.Unlock()

	if _, err := Default.ResumeJob(j.ID); err == nil {
		t.Fatal("运行中的任务不应允许继续")
	} else if got := errCode(err); got != "job_not_finished" {
		t.Fatalf("错误码应为 job_not_finished，实际 %q", got)
	}
}

// 其它任务类型没有可重放的步骤，必须明确拒绝，不能退化成重跑整批。
func TestResumeJobRejectsUnsupportedKind(t *testing.T) {
	newTestManager(t)
	j := Default.NewJob("核对歌词", "verify")
	j.SetStatus("done")
	Default.mu.Lock()
	Default.Jobs[j.ID] = j
	Default.mu.Unlock()

	if _, err := Default.ResumeJob(j.ID); err == nil {
		t.Fatal("非扫描/全自动任务不应允许继续")
	} else if got := errCode(err); got != "job_resume_unsupported" {
		t.Fatalf("错误码应为 job_resume_unsupported，实际 %q", got)
	}
	if _, err := Default.ResumeJob("nope"); err == nil {
		t.Fatal("不存在的任务应报错")
	} else if got := errCode(err); got != "job_not_found" {
		t.Fatalf("错误码应为 job_not_found，实际 %q", got)
	}
}
