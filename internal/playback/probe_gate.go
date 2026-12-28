package playback

import (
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

func (g *probeGate) acquire() bool {
	if g == nil || g.sem == nil {
		return true
	}
	timer := time.NewTimer(g.wait())
	defer timer.Stop()
	select {
	case g.sem <- struct{}{}:
		return true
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

// run 在并发槽保护下执行一次实际探测，等待槽位或执行超时即返回失败。
// 第三个返回值表示失败是否应写入短期失败缓存；熔断快速失败不应缓存，
// 否则槽位恢复后相关曲目规格仍会空白到缓存过期。
func (g *probeGate) run(fn func() (ProbeInfo, bool)) (ProbeInfo, bool, bool) {
	if g == nil {
		info, ok := fn()
		return info, ok, true
	}
	if g.allStuck() {
		return ProbeInfo{}, false, false
	}
	if !g.acquire() {
		// 只是等待并发槽超时，未真正探测，不能把「未探测」写成失败缓存。
		return ProbeInfo{}, false, false
	}
	state := &probeSlotState{}
	result := make(chan probeResult, 1)
	go func() {
		defer g.release()
		info, ok := fn()
		result <- probeResult{info: info, ok: ok}
		state.finish(g)
	}()
	timer := time.NewTimer(g.wait())
	defer timer.Stop()
	select {
	case r := <-result:
		state.finish(g)
		return r.info, r.ok, true
	case <-timer.C:
		// 定时器与结果同时就绪时优先取已完成的结果，避免把已成功的探测误判为超时。
		select {
		case r := <-result:
			state.finish(g)
			return r.info, r.ok, true
		default:
		}
		state.timeout(g)
		return ProbeInfo{}, false, true
	}
}
