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
