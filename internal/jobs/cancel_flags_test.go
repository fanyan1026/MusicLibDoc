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
	t.Cleanup(resetSlotFlags)
	lease, ok := regionSlot.TryAcquire("test-region")
	if !ok {
		t.Fatal("测试准备：region 槽位应可占用")
	}
	j := Default.NewJob("识别歌手地区", "region")
	j.setSlotLease(lease)

	if !j.RequestCancel() {
		t.Fatal("排队任务应可取消")
	}
	if regionSlot.Held() {
		t.Fatal("取消排队地区任务后必须释放 region 槽位")
	}
}

func resetSlotFlags() {
	ScanJobBusy.Store(false)
	AutoJobBusy.Store(false)
	FixJobBusy.Store(false)
	DownloadJobBusy.Store(false)
	cueSlot.running.Store(false)
	regionSlot.Revoke()
}

// 回归：watchscan 在 NewJob 暴露后、claimScanSlotLease 之前被取消（执行器已满、
// 任务还在排队），也必须释放 ScanJobBusy，否则之后所有扫描/自动任务永久 409。
func TestCancelQueuedWatchScanReleasesScanBusy(t *testing.T) {
	newTestManager(t)
	resetScanSlotLeaseForTest()
	t.Cleanup(resetScanSlotLeaseForTest)
	ScanJobBusy.Store(true)
	j := Default.NewJob("实时监控 · 增量扫描", "watchscan")
	if !j.HoldsScanSlot.Load() {
		t.Fatal("watchscan 创建时就应持有扫描槽位标记")
	}
	if !j.RequestCancel() {
		t.Fatal("排队中的 watchscan 应可取消")
	}
	if ScanJobBusy.Load() {
		t.Fatal("取消排队 watchscan 后必须释放 ScanJobBusy")
	}
	// 取消后迟到的 claim 不能登记 owner，以免抢占后来者刚拿到的槽位。
	j.claimScanSlotLease()
	scanSlotLease.mu.Lock()
	owner := scanSlotLease.jobID
	scanSlotLease.mu.Unlock()
	if owner != "" {
		t.Fatalf("取消后的迟到 claim 不应登记槽位 owner：%q", owner)
	}
}
