package store

// 多路径锁必须按统一顺序获取，并且同一路径重复出现不能重复加锁/提前释放。

import (
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestLockPathsBlocksAndUnlocksAll(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.lrc")
	b := filepath.Join(dir, "b.lrc")
	unlock := LockPaths(a, b, a) // 重复路径只锁一次。

	acquired := make(chan func(), 1)
	go func() {
		acquired <- LockPath(b)
	}()
	select {
	case u := <-acquired:
		u()
		t.Fatal("LockPath 不应在 LockPaths 持有期间拿到同一路径")
	case <-time.After(60 * time.Millisecond):
	}
	unlock()
	unlock() // 重复调用解锁必须安全。
	select {
	case u := <-acquired:
		u()
	case <-time.After(time.Second):
		t.Fatal("释放后 LockPath 应能拿到路径锁")
	}
}

func TestLockPathsOppositeOrderDoesNotDeadlock(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.lrc")
	b := filepath.Join(dir, "b.lrc")
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(reverse bool) {
			defer wg.Done()
			<-start
			for j := 0; j < 50; j++ {
				var u func()
				if reverse {
					u = LockPaths(b, a)
				} else {
					u = LockPaths(a, b)
				}
				u()
			}
		}(i%2 == 1)
	}
	close(start)
	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("逆序获取多路径锁发生死锁")
	}
}
