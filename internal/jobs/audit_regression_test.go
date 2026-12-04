package jobs

import (
	"context"
	"testing"
)

func TestMarkZombieKeepsSlotsUntilGoroutineExits(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	j := &Job{Status: "running", ctx: ctx, stop: stop}
	m := &Manager{}
	m.markZombie(j, "超时")
	if j.Status != "cancelling" {
		t.Fatalf("僵尸任务状态=%q，应为 cancelling", j.Status)
	}
	if !j.cancel || j.abortMsg == "" {
		t.Fatalf("僵尸任务未标记取消/原因：%+v", j)
	}
	if j.finished.Load() {
		t.Fatal("watchdog 不应替原 goroutine 调用 finish")
	}
	select {
	case <-ctx.Done():
	default:
		t.Fatal("僵尸任务在途请求未被中断")
	}
}
