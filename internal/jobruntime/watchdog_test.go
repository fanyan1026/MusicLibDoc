package jobruntime

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestWatchdogPolicyTriggersOnIdleRunning(t *testing.T) {
	done := make(chan struct{})
	hit := make(chan time.Duration, 1)
	policy := WatchdogPolicy{Tick: 2 * time.Millisecond, IdleLimit: 10 * time.Millisecond}
	fired := make(chan bool, 1)
	go func() {
		fired <- policy.Run(done, func() bool { return false }, func() string { return string(StateRunning) },
			func() time.Duration { return 20 * time.Millisecond }, func(d time.Duration) { hit <- d })
	}()
	select {
	case <-hit:
	case <-time.After(time.Second):
		t.Fatal("watchdog did not trigger")
	}
	select {
	case ok := <-fired:
		if !ok {
			t.Fatal("watchdog should report fired")
		}
	case <-time.After(time.Second):
		t.Fatal("watchdog did not return after firing")
	}
}

func TestWatchdogPolicyIgnoresInactiveAndStopsOnDone(t *testing.T) {
	done := make(chan struct{})
	var calls atomic.Int32
	policy := WatchdogPolicy{Tick: 2 * time.Millisecond, IdleLimit: 5 * time.Millisecond}
	result := make(chan bool, 1)
	go func() {
		result <- policy.Run(done, func() bool { return false }, func() string { return string(StateQueued) },
			func() time.Duration { return time.Hour }, func(time.Duration) { calls.Add(1) })
	}()
	time.Sleep(20 * time.Millisecond)
	close(done)
	select {
	case ok := <-result:
		if ok {
			t.Fatal("inactive state must not fire watchdog")
		}
	case <-time.After(time.Second):
		t.Fatal("watchdog did not stop on done")
	}
	if calls.Load() != 0 {
		t.Fatalf("inactive state fired %d times", calls.Load())
	}
}

func TestWatchdogPolicyStopsWhenHealthy(t *testing.T) {
	done := make(chan struct{})
	policy := WatchdogPolicy{Tick: 2 * time.Millisecond, IdleLimit: 50 * time.Millisecond}
	result := make(chan bool, 1)
	go func() {
		result <- policy.Run(done, func() bool { return true }, func() string { return string(StateRunning) },
			func() time.Duration { return time.Hour }, nil)
	}()
	select {
	case ok := <-result:
		if ok {
			t.Fatal("finished task must not fire watchdog")
		}
	case <-time.After(time.Second):
		t.Fatal("watchdog did not stop for finished task")
	}
}
