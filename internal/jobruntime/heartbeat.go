package jobruntime

import (
	"sync"
	"sync/atomic"
	"time"
)

// HeartbeatSet 管理按 token 区分的租约心跳：周期调用 renew 续租，并在连续
// 无进展达到 maxIdle 时停止心跳并回调 onIdle 回收槽位。renew 返回 false 表示
// 租约已失效，心跳自动退出。所有回调都在集合锁外执行，允许回调再次调用本集合。
//
// 并发约定：Touch 只读写进程内原子计时，不触碰槽位；Stop/StopAll 会等待心跳
// goroutine 退出，因此不能在 onIdle 回调所在 goroutine 内同步停止自己——到期
// 路径会先把 token 从集合摘除再回调，回调里的 Stop/Release 会直接安全返回。
type HeartbeatSet struct {
	mu sync.Mutex
	m  map[uint64]*slotHeartbeat
}

type slotHeartbeat struct {
	stop, done   chan struct{}
	lastProgress atomic.Int64
}

// NewHeartbeatSet 创建空的心跳集合。
func NewHeartbeatSet() *HeartbeatSet {
	return &HeartbeatSet{m: map[uint64]*slotHeartbeat{}}
}

// Start 为 token 启动心跳；同一 token 已有心跳时先停止旧的再加入新的。
func (s *HeartbeatSet) Start(token uint64, interval, maxIdle time.Duration, renew func() bool, onIdle func()) {
	if s == nil || token == 0 || interval <= 0 {
		return
	}
	hb := &slotHeartbeat{stop: make(chan struct{}), done: make(chan struct{})}
	hb.lastProgress.Store(time.Now().UnixNano())
	s.mu.Lock()
	if s.m == nil {
		s.m = map[uint64]*slotHeartbeat{}
	}
	old := s.m[token]
	s.m[token] = hb
	s.mu.Unlock()
	go func() {
		defer close(hb.done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-hb.stop:
				return
			case <-ticker.C:
				s.mu.Lock()
				expired := maxIdle > 0 && time.Since(time.Unix(0, hb.lastProgress.Load())) >= maxIdle
				current := s.m[token] == hb
				if expired && current {
					delete(s.m, token)
				}
				s.mu.Unlock()
				if expired {
					if current && onIdle != nil {
						onIdle()
					}
					return
				}
				if renew == nil || !renew() {
					return
				}
			}
		}
	}()
	if old != nil {
		// 旧的已从 map 摘除，必须显式停止；不能先停后插，否则并发 Start 会遗留孤儿心跳。
		close(old.stop)
		<-old.done
	}
}

// Touch 上报 token 仍有进展，刷新无进展计时；未知 token 静默忽略。
func (s *HeartbeatSet) Touch(token uint64) {
	if s == nil || token == 0 {
		return
	}
	s.mu.Lock()
	hb := s.m[token]
	s.mu.Unlock()
	if hb != nil {
		hb.lastProgress.Store(time.Now().UnixNano())
	}
}

// Stop 停止并移除 token 的心跳；不存在时安全返回。
func (s *HeartbeatSet) Stop(token uint64) {
	if s == nil || token == 0 {
		return
	}
	s.mu.Lock()
	hb := s.m[token]
	delete(s.m, token)
	s.mu.Unlock()
	if hb == nil {
		return
	}
	close(hb.stop)
	<-hb.done
}

// StopAll 停止并移除全部心跳，供测试重置与整体关闭使用。
func (s *HeartbeatSet) StopAll() {
	if s == nil {
		return
	}
	s.mu.Lock()
	all := make([]*slotHeartbeat, 0, len(s.m))
	for token, hb := range s.m {
		all = append(all, hb)
		delete(s.m, token)
	}
	s.mu.Unlock()
	for _, hb := range all {
		close(hb.stop)
	}
	for _, hb := range all {
		<-hb.done
	}
}
