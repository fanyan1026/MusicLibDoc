package playback

import (
	"context"
	"sync"
	"time"
)

// probeGate 管探测并发槽与挂起熔断，独立于规格缓存/singleflight。
// 超时返回的探测 goroutine 仍持有槽位直到底层 IO 返回；全部槽位都被这类
// 挂起探测占满时快速失败，避免后续请求逐个等满超时。
type probeGate struct {
	sem     chan struct{}
	timeout time.Duration // 仅测试可缩短；零值使用 probeTimeout
	mu      sync.Mutex    // 保护 stuck
	stuck   int
}

func newProbeGate(limit int) *probeGate {
	return &probeGate{sem: make(chan struct{}, limit)}
}

func (g *probeGate) wait() time.Duration {
	if g != nil && g.timeout > 0 {
		return g.timeout
	}
	return probeTimeout
}

func (g *probeGate) allStuck() bool {
	if g == nil || g.sem == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stuck >= cap(g.sem)
}

func (g *probeGate) addStuck(delta int) {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.stuck += delta
	if g.stuck < 0 {
		g.stuck = 0
	}
	g.mu.Unlock()
}

func (g *probeGate) acquireContext(ctx context.Context) bool {
	if g == nil || g.sem == nil {
		return true
	}
	timer := time.NewTimer(g.wait())
	defer timer.Stop()
	select {
	case g.sem <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	case <-timer.C:
		return false
	}
}

func (g *probeGate) release() {
	if g != nil && g.sem != nil {
		<-g.sem
	}
}

// probeSlotState 记录一次探测是否已超时返回、是否已结束，用于精确维护
// 「超时但仍占槽」的计数，避免并发完成/超时竞争导致计数泄漏。
type probeSlotState struct {
	mu       sync.Mutex
	timedOut bool
	released bool
}

func (s *probeSlotState) timeout(g *probeGate) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.released || s.timedOut {
		return
	}
	s.timedOut = true
	g.addStuck(1)
}

func (s *probeSlotState) finish(g *probeGate) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.released {
		return
	}
	s.released = true
	if s.timedOut {
		g.addStuck(-1)
	}
}

type probeRunResult struct {
	info     ProbeInfo
	ok       bool
	complete bool
}

// run 在并发槽保护下执行一次实际探测，等待槽位或执行超时即返回失败。
// 第三个返回值表示探测是否真正完成（只有完成的结果才写缓存）；等待槽位超时、
// 熔断快速失败与执行超时都属于「未完成」，不能写入失败缓存。
func (g *probeGate) run(fn func() (ProbeInfo, bool)) (ProbeInfo, bool, bool) {
	return g.runContext(context.Background(), func(ctx context.Context) (ProbeInfo, bool, bool) {
		info, ok := fn()
		return info, ok, true
	})
}

// runContext 与 run 相同，但等待槽位、等待结果与底层探测都响应 ctx 取消。
func (g *probeGate) runContext(ctx context.Context, fn func(context.Context) (ProbeInfo, bool, bool)) (ProbeInfo, bool, bool) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return ProbeInfo{}, false, false
	}
	if g == nil {
		info, ok, complete := fn(ctx)
		return info, ok, complete
	}
	if g.allStuck() {
		return ProbeInfo{}, false, false
	}
	if !g.acquireContext(ctx) {
		// 等待并发槽超时或被取消，未真正探测，不能把「未探测」写成失败缓存。
		return ProbeInfo{}, false, false
	}
	state := &probeSlotState{}
	result := make(chan probeRunResult, 1)
	// 子 ctx 在超时/取消返回时由 defer 取消：底层阻塞探测必须收到取消信号
	// 尽快退出并释放槽位，不能把 goroutine 永远挂在那里。
	probeCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		defer g.release()
		info, ok, complete := fn(probeCtx)
		result <- probeRunResult{info: info, ok: ok, complete: complete}
		state.finish(g)
	}()
	timer := time.NewTimer(g.wait())
	defer timer.Stop()
	select {
	case r := <-result:
		state.finish(g)
		return r.info, r.ok, r.complete
	case <-ctx.Done():
		select {
		case r := <-result:
			state.finish(g)
			return r.info, r.ok, r.complete
		default:
		}
		state.timeout(g)
		return ProbeInfo{}, false, false
	case <-timer.C:
		// 定时器与结果同时就绪时优先取已完成的结果，避免把已成功的探测误判为超时。
		select {
		case r := <-result:
			state.finish(g)
			return r.info, r.ok, r.complete
		default:
		}
		state.timeout(g)
		return ProbeInfo{}, false, false
	}
}
