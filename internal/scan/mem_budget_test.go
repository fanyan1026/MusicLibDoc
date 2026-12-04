package scan

import (
	"testing"
	"time"
)

func TestMemBudgetBlocksAndClamps(t *testing.T) {
	b := newMemBudget(100 << 20)
	held := b.acquire(90 << 20)
	if held != 90<<20 {
		t.Fatalf("正常申请应原样返回，实际 %d", held)
	}

	done := make(chan int64, 1)
	go func() { done <- b.acquire(90 << 20) }()
	select {
	case <-done:
		t.Fatal("预算不足时第二个申请不应立即通过")
	case <-time.After(50 * time.Millisecond):
	}
	b.release(held)
	select {
	case n := <-done:
		if n != 90<<20 {
			t.Fatalf("释放后应拿到申请额度，实际 %d", n)
		}
		b.release(n)
	case <-time.After(time.Second):
		t.Fatal("释放预算后第二个申请仍被阻塞")
	}

	single := newMemBudget(10 << 20)
	if n := single.acquire(100 << 20); n != 10<<20 {
		t.Fatalf("超大文件应夹到预算上限，实际 %d", n)
	}
}
