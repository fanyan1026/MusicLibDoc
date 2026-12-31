package playback

import (
	"context"
	"testing"
	"time"
)

func TestProbeGateSlotWaitTimeoutNotCached(t *testing.T) {
	g := newProbeGate(1)
	g.timeout = 20 * time.Millisecond

	// 模拟正常慢探测占满并发槽，但尚未超时进入熔断。
	g.sem <- struct{}{}
	called := false
	_, ok, cacheFailure := g.run(func() (ProbeInfo, bool) {
		called = true
		return ProbeInfo{Codec: "flac"}, true
	})
	if called {
		t.Fatal("等待并发槽超时不应执行实际探测")
	}
	if ok || cacheFailure {
		t.Fatalf("等待并发槽超时应失败且不写失败缓存：ok=%v cacheFailure=%v", ok, cacheFailure)
	}

	// 槽位释放后再次探测应立即成功，不受前一次等待超时影响。
	g.release()
	info, ok, cacheFailure := g.run(func() (ProbeInfo, bool) {
		return ProbeInfo{Codec: "flac"}, true
	})
	if !ok || !cacheFailure || info.Codec != "flac" {
		t.Fatalf("槽位恢复后应正常探测成功：info=%+v ok=%v cacheFailure=%v", info, ok, cacheFailure)
	}
}

func TestProbeGateTimeoutCancelsUnderlyingProbe(t *testing.T) {
	g := newProbeGate(1)
	g.timeout = 25 * time.Millisecond
	canceled := make(chan struct{})
	started := make(chan struct{})
	info, ok, complete := g.runContext(context.Background(), func(ctx context.Context) (ProbeInfo, bool, bool) {
		close(started)
		<-ctx.Done()
		close(canceled)
		return ProbeInfo{}, false, false
	})
	if ok || complete || info.Codec != "" {
		t.Fatalf("探测超时应返回未完成：info=%+v ok=%v complete=%v", info, ok, complete)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("底层探测未启动")
	}
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("超时后底层探测必须收到 context 取消")
	}
	deadline := time.Now().Add(time.Second)
	for g.allStuck() || len(g.sem) != 0 {
		if time.Now().After(deadline) {
			t.Fatalf("取消后的探测应清理挂起计数与并发槽：stuck=%v sem=%d", g.allStuck(), len(g.sem))
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestProbeGateContextCanceledBeforeRun(t *testing.T) {
	g := newProbeGate(1)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	called := false
	_, ok, complete := g.runContext(ctx, func(context.Context) (ProbeInfo, bool, bool) {
		called = true
		return ProbeInfo{Codec: "flac"}, true, true
	})
	if called || ok || complete {
		t.Fatalf("已取消的请求不应开始探测：called=%v ok=%v complete=%v", called, ok, complete)
	}
}

func TestProbeCacheKeyDoesNotCollideOnPipes(t *testing.T) {
	a := probeCacheKey("x", "y|z", 1, 2)
	b := probeCacheKey("x|y", "z", 1, 2)
	if a == b {
		t.Fatalf("文件名含 '|' 时缓存键不能碰撞：%q", a)
	}
}
