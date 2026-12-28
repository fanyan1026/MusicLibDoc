package jobruntime

import "sync"

// Slot 是一个具名独占槽位。TryAcquire 返回带单调递增 token 的 Lease；
// Release 只在 token/owner 仍匹配时成功，Revoke 用于租约到期或崩溃回收时强制收回。
type Slot struct {
	name  string
	mu    sync.Mutex
	held  bool
	owner string
	token uint64
	seq   uint64
}

// Lease 是一次成功的槽位占用凭证。零值表示未持有任何槽位，Release 安全无效。
type Lease struct {
	slot  *Slot
	owner string
	token uint64
}

// NewSlot 创建具名槽位。name 只用于诊断和后续状态展示。
func NewSlot(name string) *Slot {
	return &Slot{name: name}
}

// TryAcquire 尝试占用槽位；已被占用时返回 false 且不改动现有持有者。
func (s *Slot) TryAcquire(owner string) (Lease, bool) {
	if s == nil {
		return Lease{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held {
		return Lease{}, false
	}
	s.seq++
	s.held = true
	s.owner = owner
	s.token = s.seq
	return Lease{slot: s, owner: owner, token: s.token}, true
}

// Release 释放该 Lease 持有的槽位；token 不匹配（槽位已被接管或强制回收）时返回 false，
// 绝不误清后来者的占用。
func (l Lease) Release() bool {
	if l.slot == nil || l.token == 0 {
		return false
	}
	s := l.slot
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.held || s.token != l.token || s.owner != l.owner {
		return false
	}
	s.held = false
	s.owner = ""
	s.token = 0
	return true
}

// Revoke 强制收回槽位，供租约过期、看门狗回收或测试清理使用。
// 被收回的旧 Lease 之后 Release 会因 token 不匹配而失败。
func (s *Slot) Revoke() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.held {
		return false
	}
	s.held = false
	s.owner = ""
	s.token = 0
	return true
}

// Held 报告槽位当前是否被占用。
func (s *Slot) Held() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.held
}

// Load 是旧 atomic.Bool 槽位布尔值的只读兼容接口，语义等同 Held。
// 新代码直接使用 Held/TryAcquire。
func (s *Slot) Load() bool { return s.Held() }

// Store 是旧 atomic.Bool 槽位布尔值的迁移兼容接口：Store(false) 等价于强制回收，
// Store(true) 占用槽位。生产路径必须使用 TryAcquire/Lease 管理槽位，避免绕过 fencing。
func (s *Slot) Store(held bool) {
	if s == nil {
		return
	}
	if !held {
		s.Revoke()
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held {
		return
	}
	s.seq++
	s.held = true
	s.owner = "legacy"
	s.token = s.seq
}

// CompareAndSwap 是旧 atomic.Bool 槽位布尔值的迁移兼容接口；仅用于保留旧测试夹具和
// 过渡调用方，生产任务路径应使用 TryAcquire 获取 Lease。
func (s *Slot) CompareAndSwap(old, new bool) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held != old {
		return false
	}
	if new {
		if !s.held {
			s.seq++
			s.held = true
			s.owner = "legacy"
			s.token = s.seq
		}
		return true
	}
	s.held = false
	s.owner = ""
	s.token = 0
	return true
}
