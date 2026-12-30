package app

import (
	"context"
	"testing"
)

type coverGCTestLease struct {
	token   uint64
	valid   bool
	claimed bool
	held    bool
}

func (l *coverGCTestLease) deps(gc CoverStoreGCRunner) CoverGCDeps {
	return CoverGCDeps{
		ClaimSlot: func(owner string) (uint64, bool) {
			if l.claimed {
				return 0, false
			}
			l.claimed = true
			l.held = true
			l.valid = true
			l.token++
			return l.token, true
		},
		ReleaseSlot: func(owner string, token uint64) {
			if token == l.token {
				l.held = false
				l.valid = false
			}
		},
		RenewSlot:  func(owner string, token uint64) bool { return token == l.token && l.valid },
		LeaseValid: func(owner string, token uint64) bool { return token == l.token && l.valid },
		DBCorrupt:  func() bool { return false },
		RunGC:      gc,
		SlotHeld:   func() bool { return l.held },
	}
}

// 手动封面 GC 长任务在每次删除前通过 abort 回调续租；租约被回收或请求取消后
// 立即停止删除，不会拿着过期引用快照继续删新封面。
func TestCoverGCLeaseRenewAndAbort(t *testing.T) {
	lease := &coverGCTestLease{}
	var abortCalls int
	deps := lease.deps(func(force bool, abort ...func() bool) (int64, int, int, int) {
		if !force || len(abort) != 1 {
			t.Fatalf("force/abort 参数不对：force=%v abort=%d", force, len(abort))
		}
		abortCalls++
		if abort[0]() {
			t.Fatal("lease 仍有效时 abort 应续租并返回 false")
		}
		// 模拟 GC 阻塞超过宽限期：租约被回收，新任务接管槽位。
		lease.token++
		lease.valid = true
		lease.held = true
		if !abort[0]() {
			t.Fatal("lease 已失效时 abort 必须返回 true，让 GC 停止删除")
		}
		return 1, 1, 0, 0
	})
	s := New()
	_, uerr := s.Media.CoverGC(context.Background(), deps)
	if uerr == nil || uerr.Code != "cover_gc_lease_expired" {
		t.Fatalf("lease 失效应返回 cover_gc_lease_expired：%+v", uerr)
	}
	if abortCalls != 1 {
		t.Fatalf("abortCalls=%d", abortCalls)
	}
	// 旧 GC 的迟到释放不能清掉新持有者的槽位。
	if !lease.held || !lease.valid {
		t.Fatal("旧 GC 收尾不应影响新持有者")
	}
}

// 请求取消（客户端断开）同样中止封面 GC，不继续删文件。
func TestCoverGCLeaseAbortOnContextCancel(t *testing.T) {
	lease := &coverGCTestLease{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	abortedByCancel := false
	deps := lease.deps(func(force bool, abort ...func() bool) (int64, int, int, int) {
		abortedByCancel = abort[0]()
		return 0, 0, 0, 0
	})
	s := New()
	_, uerr := s.Media.CoverGC(ctx, deps)
	if uerr == nil || uerr.Code != "request_aborted" {
		t.Fatalf("请求取消应返回 request_aborted：%+v", uerr)
	}
	if !abortedByCancel {
		t.Fatal("请求取消后 abort 应为 true")
	}
	if lease.held {
		t.Fatal("请求结束后应释放槽位")
	}
}
