package playback

import (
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

func TestProbeCacheKeyDoesNotCollideOnPipes(t *testing.T) {
	a := probeCacheKey("x", "y|z", 1, 2)
	b := probeCacheKey("x|y", "z", 1, 2)
	if a == b {
		t.Fatalf("文件名含 '|' 时缓存键不能碰撞：%q", a)
	}
}
