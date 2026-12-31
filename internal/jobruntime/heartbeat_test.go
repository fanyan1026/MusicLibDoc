package jobruntime

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestHeartbeatSetRenewsUntilStopped(t *testing.T) {
	hs := NewHeartbeatSet()
	var calls atomic.Int32
	renewed := make(chan struct{}, 1)
	hs.Start(1, 5*time.Millisecond, 0, func() bool {
		calls.Add(1)
		select {
		case renewed <- struct{}{}:
		default:
		}
		return true
	}, nil)
	select {
	case <-renewed:
	case <-time.After(2 * time.Second):
		t.Fatal("心跳未触发续租")
	}
	hs.Stop(1)
	n := calls.Load()
	time.Sleep(30 * time.Millisecond)
	if got := calls.Load(); got != n {
		t.Fatalf("Stop 后仍触发续租：前 %d 次，后 %d 次", n, got)
	}
}

func TestHeartbeatSetIdleCallbackRunsOnce(t *testing.T) {
	hs := NewHeartbeatSet()
	var renewed atomic.Int32
	idle := make(chan struct{}, 2)
	hs.Start(1, 5*time.Millisecond, 25*time.Millisecond, func() bool {
		renewed.Add(1)
		return true
	}, func() { idle <- struct{}{} })
	select {
	case <-idle:
	case <-time.After(2 * time.Second):
		t.Fatal("无进展达到上限后未触发回收回调")
	}
	select {
	case <-idle:
		t.Fatal("回收回调不应重复触发")
	case <-time.After(25 * time.Millisecond):
	}
	hs.Stop(1)
}

func TestHeartbeatSetTouchResetsIdleWindow(t *testing.T) {
	hs := NewHeartbeatSet()
	idle := make(chan struct{}, 1)
	hs.Start(1, 5*time.Millisecond, 40*time.Millisecond, func() bool { return true }, func() { idle <- struct{}{} })
	for deadline := time.Now().Add(120 * time.Millisecond); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		hs.Touch(1)
		select {
		case <-idle:
			t.Fatal("持续上报进展时不应回收")
		default:
		}
	}
	select {
	case <-idle:
	case <-time.After(2 * time.Second):
		t.Fatal("停止上报进展后未按无进展上限回收")
	}
	hs.Stop(1)
}

func TestHeartbeatSetConcurrentStartStopsAllHeartbeats(t *testing.T) {
	hs := NewHeartbeatSet()
	var calls atomic.Int32
	for round := 0; round < 8; round++ {
		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				hs.Start(1, time.Millisecond, 0, func() bool {
					calls.Add(1)
					return true
				}, nil)
			}()
		}
		wg.Wait()
	}
	hs.Stop(1)
	n := calls.Load()
	time.Sleep(30 * time.Millisecond)
	if got := calls.Load(); got != n {
		t.Fatalf("并发 Start 后 Stop 仍遗留心跳续租：前 %d 次，后 %d 次", n, got)
	}
	hs.StopAll()
}

func TestHeartbeatSetRenewFalseStopsAndStopAll(t *testing.T) {
	hs := NewHeartbeatSet()
	var calls atomic.Int32
	hs.Start(1, 5*time.Millisecond, 0, func() bool {
		return calls.Add(1) < 2
	}, nil)
	time.Sleep(40 * time.Millisecond)
	if got := calls.Load(); got < 2 {
		t.Fatalf("renew 返回 false 前应至少调用两次，实际 %d", got)
	}
	// renew 返回 false 后自动退出；StopAll 对已退出的心跳也应安全。
	hs.Start(2, 5*time.Millisecond, 0, func() bool { return true }, nil)
	hs.StopAll()
	hs.Stop(1)
	hs.Stop(2)
}
