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

// 取消扫描时必须能把卡在等待里的 worker 立刻放走：否则要等手上那个
// 大文件读完，表现为「点了取消，进程还在跑」。
func TestMemBudgetCloseReleasesWaiters(t *testing.T) {
	b := newMemBudget(100 << 20)
	held := b.acquire(90 << 20)
	defer b.release(held)

	done := make(chan int64, 1)
	go func() { done <- b.acquire(90 << 20) }()
	select {
	case <-done:
		t.Fatal("预算不足时不应立即通过")
	case <-time.After(50 * time.Millisecond):
	}
	b.Close()
	select {
	case n := <-done:
		if n != 0 {
			t.Fatalf("关闭后等待者应拿到 0（表示放弃），实际 %d", n)
		}
	case <-time.After(time.Second):
		t.Fatal("Close 没有唤醒正在等待的 worker")
	}

	// 关闭后的新申请同样直接返回 0。
	if n := b.acquire(90 << 20); n != 0 {
		t.Fatalf("关闭后新申请应返回 0，实际 %d", n)
	}
	// release(0)（由调用方 defer）不能把 used 减成负数或影响后续统计。
	b.release(0)
	if b.used != 90<<20 {
		t.Fatalf("release(0) 改动了已用额度，实际 %d", b.used)
	}
	// 重复 Close 无害。
	b.Close()
}
