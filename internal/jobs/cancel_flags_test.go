package jobs

import (
	"testing"
)

// 回归：排队中的 CUE / 地区任务被取消后，独立运行标志必须释放，
// 否则同类功能会一直 409 到进程重启。
func TestCancelQueuedCueReleasesFlag(t *testing.T) {
	resetSlotFlags()
	cueSlot.running.Store(true)
	ScanJobBusy.Store(true)
	j := Default.NewJob("CUE 分割", "cue")
	j.HoldsScanSlot.Store(true)
	j.HoldsCueSlot.Store(true)

	if !j.RequestCancel() {
		t.Fatal("排队任务应可取消")
	}
	if cueSlot.running.Load() {
		t.Fatal("取消排队 CUE 任务后必须释放 cueSlot.running")
	}
	if ScanJobBusy.Load() {
		t.Fatal("取消排队任务后扫描槽位也必须释放")
	}
}

func TestCancelQueuedRegionReleasesFlag(t *testing.T) {
	resetSlotFlags()
	regionJobRunning.Store(true)
	j := Default.NewJob("识别歌手地区", "region")
	j.HoldsRegionSlot.Store(true)

	if !j.RequestCancel() {
		t.Fatal("排队任务应可取消")
	}
	if regionJobRunning.Load() {
		t.Fatal("取消排队地区任务后必须释放 regionJobRunning")
	}
}

func resetSlotFlags() {
	ScanJobBusy.Store(false)
	AutoJobBusy.Store(false)
	FixJobBusy.Store(false)
	DownloadJobBusy.Store(false)
	cueSlot.running.Store(false)
	regionJobRunning.Store(false)
}
