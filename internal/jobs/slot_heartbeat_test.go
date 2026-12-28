package jobs

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestStartScanSlotHeartbeatRenewsPastTTL(t *testing.T) {
	resetScanSlotLeaseForTest()
	ScanJobBusy.Store(false)
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	var nowNanos atomic.Int64
	nowNanos.Store(base.UnixNano())
	scanSlotNowForTest = func() time.Time { return time.Unix(0, nowNanos.Load()) }
	oldEvery := scanSlotHeartbeatEvery
	scanSlotHeartbeatEvery = 5 * time.Millisecond
	t.Cleanup(func() {
		resetScanSlotLeaseForTest()
		ScanJobBusy.Store(false)
		scanSlotNowForTest = nil
		scanSlotHeartbeatEvery = oldEvery
	})

	token, ok := ClaimScanSlot("manual-write")
	if !ok {
		t.Fatal("应能抢到空槽位")
	}
	StartScanSlotHeartbeat("manual-write", token)
	// 把假时钟拨到 40 分钟后，等心跳续租把到期时间推到 85 分钟。
	nowNanos.Store(base.Add(40 * time.Minute).UnixNano())
	deadline := time.Now().Add(2 * time.Second)
	for {
		scanSlotLease.mu.Lock()
		exp := scanSlotLease.expires
		scanSlotLease.mu.Unlock()
		if exp.After(base.Add(80 * time.Minute)) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("心跳未续租：expires=%v", exp)
		}
		time.Sleep(2 * time.Millisecond)
	}
	// 超过原始 45 分钟 TTL、但仍在续租有效期内：janitor 不应清槽。
	nowNanos.Store(base.Add(46 * time.Minute).UnixNano())
	expireScanSlotLeases(scanSlotNow())
	if !ScanSlotLeaseValid("manual-write", token) || !ScanJobBusy.Load() {
		t.Fatal("心跳续租后不应被 janitor 提前清槽")
	}
	ReleaseScanSlot("manual-write", token)
	if ScanJobBusy.Load() || ScanSlotLeaseValid("manual-write", token) {
		t.Fatal("释放后槽位应失效")
	}
}

// 心跳按“无进展时长”回收：持续上报进展的慢请求可以超过 maxHold 而不被截断，
// 停止上报后才在无进展窗口到期时回收槽位。
func TestStartScanSlotHeartbeatProgressResetsIdleWindow(t *testing.T) {
	resetScanSlotLeaseForTest()
	ScanJobBusy.Store(false)
	oldEvery, oldMax := scanSlotHeartbeatEvery, scanSlotHeartbeatMax
	scanSlotHeartbeatEvery = 5 * time.Millisecond
	scanSlotHeartbeatMax = 60 * time.Millisecond
	t.Cleanup(func() {
		resetScanSlotLeaseForTest()
		ScanJobBusy.Store(false)
		scanSlotHeartbeatEvery, scanSlotHeartbeatMax = oldEvery, oldMax
	})

	token, ok := ClaimScanSlot("manual-write")
	if !ok {
		t.Fatal("应能抢到空槽位")
	}
	StartScanSlotHeartbeat("manual-write", token)
	// 持续上报进展 200ms，远超 60ms 的无进展上限；槽位必须仍然有效。
	progressDeadline := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(progressDeadline) {
		TouchScanSlotHeartbeat(token)
		if !ScanSlotLeaseValid("manual-write", token) {
			t.Fatal("持续有进展的请求不应被心跳回收")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !ScanJobBusy.Load() {
		t.Fatal("持续有进展时槽位不应被释放")
	}
	// 停止上报后，无进展窗口到期应主动回收。
	waitDeadline := time.Now().Add(2 * time.Second)
	for ScanSlotLeaseValid("manual-write", token) || ScanJobBusy.Load() {
		if time.Now().After(waitDeadline) {
			t.Fatal("无进展达到上限后未回收槽位")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// 心跳必须有上限：handler 卡死时到达上限后主动回收槽位，不能永久占用。
func TestStartScanSlotHeartbeatStopsAtMaxHold(t *testing.T) {
	resetScanSlotLeaseForTest()
	ScanJobBusy.Store(false)
	oldEvery, oldMax := scanSlotHeartbeatEvery, scanSlotHeartbeatMax
	scanSlotHeartbeatEvery = 5 * time.Millisecond
	scanSlotHeartbeatMax = 40 * time.Millisecond
	t.Cleanup(func() {
		resetScanSlotLeaseForTest()
		ScanJobBusy.Store(false)
		scanSlotHeartbeatEvery, scanSlotHeartbeatMax = oldEvery, oldMax
	})

	token, ok := ClaimScanSlot("manual-write")
	if !ok {
		t.Fatal("应能抢到空槽位")
	}
	StartScanSlotHeartbeat("manual-write", token)
	deadline := time.Now().Add(2 * time.Second)
	for ScanJobBusy.Load() || ScanSlotLeaseValid("manual-write", token) {
		if time.Now().After(deadline) {
			t.Fatal("心跳到达上限后未回收槽位")
		}
		time.Sleep(5 * time.Millisecond)
	}
	// 已回收的 token 必须失效，且新请求可以重新占用槽位。
	if ScanSlotLeaseValid("manual-write", token) {
		t.Fatal("超时回收后的 token 应失效")
	}
	next, ok := ClaimScanSlot("manual-write")
	if !ok {
		t.Fatal("超时回收后槽位应可再次占用")
	}
	ReleaseScanSlot("manual-write", next)
}
