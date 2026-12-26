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