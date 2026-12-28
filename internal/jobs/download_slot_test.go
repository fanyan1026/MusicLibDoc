package jobs

import "testing"

// TestStartDownloadRefusesWhenDownloadBusy 锁住 JMP-02：download 槽位已被占用时
// 新的下载任务应返回 nil，调用方据此提示「已有下载任务在进行」。
func TestStartDownloadRefusesWhenDownloadBusy(t *testing.T) {
	lease, ok := DownloadJobBusy.TryAcquire("other-download")
	if !ok {
		t.Fatal("测试准备：download 槽位应空闲")
	}
	t.Cleanup(func() { lease.Release() })

	if j := Default.StartDownload(DownloadRequest{}, "测试下载"); j != nil {
		t.Fatalf("下载槽位已占用时 StartDownload 应返回 nil，got=%v", j)
	}
	if !DownloadJobBusy.Held() {
		t.Fatal("返回 nil 时不得释放别人持有的下载槽位")
	}
}

// TestQueuedDownloadCancelReleasesSlot 锁住排队下载被取消后槽位能释放，
// 否则后续下载会一直被 409 挡住。
func TestQueuedDownloadCancelReleasesSlot(t *testing.T) {
	lease, ok := DownloadJobBusy.TryAcquire("queued-download")
	if !ok {
		t.Fatal("测试准备：download 槽位应空闲")
	}
	j := &Job{ID: "queued-download", Kind: "download", Status: "queued"}
	j.addSlotLease(lease)
	j.HoldsDownloadSlot.Store(true)
	if !j.RequestCancel() {
		t.Fatal("排队的下载任务应接受取消")
	}
	if DownloadJobBusy.Held() {
		t.Fatal("取消排队中的下载后必须释放下载槽位")
	}
}
