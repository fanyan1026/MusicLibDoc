package jobs

import (
	"context"
	"testing"
	"time"
)

func TestManualWriteLeaseZeroValueIsDryRun(t *testing.T) {
	var lease ManualWriteLease
	if !lease.Valid() {
		t.Fatal("零值租约应视为 dry_run 有效")
	}
	if lease.Alive() != nil {
		t.Fatal("零值租约不应返回心跳回调")
	}
	lease.Release() // 不应 panic 或影响槽位
}

func TestManualWriteLeaseReleaseIsIdempotentAndInvalid(t *testing.T) {
	m := NewManager()
	lease, fail := m.BeginManualWrite(context.Background(), time.Second, 10*time.Millisecond)
	if fail != nil {
		t.Fatalf("空槽位应能获取租约：%+v", fail)
	}
	if !lease.Valid() {
		t.Fatal("获取后租约应有效")
	}
	lease.Release()
	if lease.Valid() {
		t.Fatal("释放后租约应立即失效")
	}
	lease.Release() // 重复释放安全
}

func TestBeginManualWriteRejectsOrganizeBusy(t *testing.T) {
	m := NewManager()
	_ = m.NewJob("整理入库", "organize")
	if _, fail := m.BeginManualWrite(context.Background(), time.Second, 10*time.Millisecond); fail == nil || fail.Code != "organize_busy" {
		t.Fatalf("整理任务运行中应返回 organize_busy，实际 %+v", fail)
	}
	m2 := NewManager()
	_ = m2.NewJob("全自动整理", "auto")
	if _, fail := m2.BeginManualWrite(context.Background(), time.Second, 10*time.Millisecond); fail == nil || fail.Code != "organize_busy" {
		t.Fatalf("全自动整理任务运行中应返回 organize_busy，实际 %+v", fail)
	}
}
