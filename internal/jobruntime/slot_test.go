package jobruntime

import "testing"

func TestSlotTryAcquireReleaseAndFencing(t *testing.T) {
	slot := NewSlot("lossless")
	if slot.Held() {
		t.Fatal("新槽位不应已被占用")
	}
	lease1, ok := slot.TryAcquire("job-1")
	if !ok || !slot.Held() {
		t.Fatal("首次占用应成功")
	}
	if _, ok := slot.TryAcquire("job-2"); ok {
		t.Fatal("已占用时再次 Acquire 应失败")
	}
	// 强制回收后，旧 Lease 的迟到 Release 不能清掉新持有者。
	if !slot.Revoke() {
		t.Fatal("Revoke 应成功")
	}
	lease2, ok := slot.TryAcquire("job-2")
	if !ok {
		t.Fatal("Revoke 后新持有者应可占用")
	}
	if lease1.Release() {
		t.Fatal("旧 Lease 迟到 Release 不应成功")
	}
	if !slot.Held() {
		t.Fatal("迟到 Release 不应清掉新持有者")
	}
	if !lease2.Release() {
		t.Fatal("当前 Lease Release 应成功")
	}
	if slot.Held() {
		t.Fatal("Release 后槽位应为空")
	}
	// 零值 Lease 与重复 Release 安全且无副作用。
	var zero Lease
	if zero.Release() || lease2.Release() {
		t.Fatal("零值/重复 Release 应返回 false")
	}
}

func TestSlotLegacyBoolCompatibility(t *testing.T) {
	slot := NewSlot("legacy")
	if slot.Load() {
		t.Fatal("新槽位 Load 应为 false")
	}
	slot.Store(true)
	if !slot.Load() {
		t.Fatal("Store(true) 后 Load 应为 true")
	}
	if _, ok := slot.TryAcquire("job"); ok {
		t.Fatal("legacy 占用期间 TryAcquire 应失败")
	}
	if !slot.CompareAndSwap(true, false) {
		t.Fatal("CAS(true,false) 应成功")
	}
	if slot.Load() {
		t.Fatal("CAS 释放后 Load 应为 false")
	}
	if !slot.CompareAndSwap(false, true) || !slot.Load() {
		t.Fatal("CAS(false,true) 应占用槽位")
	}
	if slot.CompareAndSwap(false, true) {
		t.Fatal("已占用时 CAS(false,true) 应失败")
	}
	slot.Store(false)
	if slot.Load() {
		t.Fatal("Store(false) 应释放槽位")
	}
}

func TestSlotRevokeIdleAndNil(t *testing.T) {
	slot := NewSlot("x")
	if slot.Revoke() {
		t.Fatal("空槽位 Revoke 应返回 false")
	}
	var nilSlot *Slot
	if nilSlot.Held() || nilSlot.Revoke() {
		t.Fatal("nil 槽位应安全")
	}
	if _, ok := nilSlot.TryAcquire("x"); ok {
		t.Fatal("nil 槽位 TryAcquire 应失败")
	}
}
