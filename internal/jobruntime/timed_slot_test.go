package jobruntime

import (
	"testing"
	"time"
)

func TestTimedSlotExpiryAndFencing(t *testing.T) {
	slot := NewTimedSlot("scan", time.Minute, 2*time.Hour)
	base := time.Unix(1000, 0)
	lease, ok := slot.TryAcquireAt("job-1", "meta-1", base)
	if !ok || lease.Token() == 0 {
		t.Fatal("空闲时应能占用")
	}
	if !slot.Valid("job-1", lease.Token(), base.Add(30*time.Second)) {
		t.Fatal("有效期内应通过校验")
	}
	if slot.Valid("job-1", lease.Token(), base.Add(time.Minute)) {
		t.Fatal("到期时刻应判定过期")
	}
	if slot.Renew("job-1", lease.Token(), base.Add(time.Minute)) {
		t.Fatal("已过期租约不能靠迟到续租复活")
	}
	if !slot.Renew("job-1", lease.Token(), base.Add(30*time.Second)) {
		t.Fatal("有效期内应能续租")
	}
	if !slot.Valid("job-1", lease.Token(), base.Add(80*time.Second)) {
		t.Fatal("续租后应延长有效期")
	}
	// 过期回收时先执行回调再清空槽位，回调可读取 meta 并撤销关联资源。
	called := false
	meta, reason, reclaimed := slot.ReclaimDue("job-1", lease.Token(), base.Add(2*time.Minute), false, func(m any) {
		called = true
		if m != "meta-1" {
			t.Fatalf("回调 meta 不符：%v", m)
		}
	})
	if !reclaimed || reason != ReclaimExpired || meta != "meta-1" || !called {
		t.Fatalf("应按时过期回收：reclaimed=%v reason=%v meta=%v called=%v", reclaimed, reason, meta, called)
	}
	if slot.Held() || slot.Valid("job-1", lease.Token(), base.Add(80*time.Second)) {
		t.Fatal("回收后旧租约必须失效")
	}
	if lease.Release() {
		t.Fatal("回收后迟到 Release 不能成功")
	}
}

func TestTimedSlotQueueRenewAndTimeout(t *testing.T) {
	slot := NewTimedSlot("scan", time.Minute, 2*time.Hour)
	base := time.Unix(2000, 0)
	lease, ok := slot.TryAcquireAt("job-1", nil, base)
	if !ok {
		t.Fatal("应能占用")
	}
	// 排队任务超过 TTL 仍可由原持有者续租，但队列总等待超上限后必须失败。
	if !slot.RenewQueued("job-1", lease.Token(), base.Add(5*time.Minute)) {
		t.Fatal("排队等待未超上限时应续租")
	}
	if slot.RenewQueued("job-1", lease.Token(), base.Add(2*time.Hour)) {
		t.Fatal("排队超时应拒绝续租")
	}
	_, reason, reclaimed := slot.ReclaimDue("job-1", lease.Token(), base.Add(2*time.Hour), true, nil)
	if !reclaimed || reason != ReclaimQueueTimeout {
		t.Fatalf("应按排队超时回收：reclaimed=%v reason=%v", reclaimed, reason)
	}
	// 非排队状态即使 queuedSince 很老也不触发排队超时。
	lease2, _ := slot.TryAcquireAt("job-2", nil, base)
	if _, _, ok := slot.ReclaimDue("job-2", lease2.Token(), base.Add(3*time.Hour), false, nil); !ok {
		t.Fatal("非排队任务超过租约本身仍应按过期回收")
	}
	lease3, _ := slot.TryAcquireAt("job-3", nil, base)
	if _, reason, ok := slot.ReclaimDue("job-3", lease3.Token(), base.Add(30*time.Second), false, nil); ok {
		t.Fatalf("有效租约不应被回收：reason=%v", reason)
	}
	slot.Shorten("job-3", lease3.Token(), base.Add(10*time.Second))
	if slot.Valid("job-3", lease3.Token(), base.Add(10*time.Second)) {
		t.Fatal("Shorten 应把截止时间提前")
	}
	if snap := slot.Snapshot(); snap.Owner != "job-3" || snap.Expires != base.Add(10*time.Second) {
		t.Fatalf("Shorten 后快照不符：%+v", snap)
	}
}

func TestSlotSnapshotAndRelease(t *testing.T) {
	slot := NewTimedSlot("scan", time.Minute, time.Hour)
	base := time.Unix(3000, 0)
	lease, _ := slot.TryAcquireAt("owner", 42, base)
	snap := slot.Snapshot()
	if !snap.Held || snap.Owner != "owner" || snap.Token != lease.Token() || snap.Meta != 42 {
		t.Fatalf("快照不符：%+v", snap)
	}
	if snap.Expires != base.Add(time.Minute) || snap.QueuedSince != base {
		t.Fatalf("时间字段不符：%+v", snap)
	}
	if slot.Release("other", lease.Token()) {
		t.Fatal("owner 不匹配不能释放")
	}
	if !lease.Release() || slot.Held() {
		t.Fatal("匹配的 lease 应能释放")
	}
}
