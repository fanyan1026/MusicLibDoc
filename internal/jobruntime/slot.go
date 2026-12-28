package jobruntime

import (
	"sync"
	"time"
)

// Slot 是一个具名独占槽位。TryAcquire 返回带单调递增 token 的 Lease；
// Release 只在 token/owner 仍匹配时成功，Revoke 用于租约到期或崩溃回收时强制收回。
// NewTimedSlot 额外启用 TTL、排队最长等待与到期回收，供共享重任务槽位使用。
type Slot struct {
	name         string
	mu           sync.Mutex
	held         bool
	owner        string
	token        uint64
	seq          uint64
	ttl          time.Duration
	queueMaxWait time.Duration
	expires      time.Time
	queuedSince  time.Time
	meta         any
}

// Lease 是一次成功的槽位占用凭证。零值表示未持有任何槽位，Release 安全无效。
type Lease struct {
	slot  *Slot
	owner string
	token uint64
}

// SlotSnapshot 是槽位状态的只读快照，供诊断与租约清理判断使用。
type SlotSnapshot struct {
	Held        bool
	Owner       string
	Token       uint64
	Meta        any
	Expires     time.Time
	QueuedSince time.Time
}

// ReclaimReason 说明租约被回收的原因。
type ReclaimReason int

const (
	ReclaimNone ReclaimReason = iota
	ReclaimExpired
	ReclaimQueueTimeout
)

// NewSlot 创建具名槽位。name 只用于诊断和后续状态展示。
func NewSlot(name string) *Slot {
	return &Slot{name: name}
}

// NewTimedSlot 创建带默认 TTL 与排队等待上限的槽位。ttl<=0 表示不按时间过期；
// queueMaxWait<=0 表示不限制排队等待时长。
func NewTimedSlot(name string, ttl, queueMaxWait time.Duration) *Slot {
	return &Slot{name: name, ttl: ttl, queueMaxWait: queueMaxWait}
}

// Token 返回该凭证的 fencing token；零值 Lease 返回 0。
func (l Lease) Token() uint64 { return l.token }

// Owner 返回该凭证登记的所有者；零值 Lease 返回空串。
func (l Lease) Owner() string { return l.owner }

// TryAcquire 尝试占用槽位；已被占用时返回 false 且不改动现有持有者。
func (s *Slot) TryAcquire(owner string) (Lease, bool) {
	return s.TryAcquireAt(owner, nil, time.Now())
}

// TryAcquireAt 在指定时刻尝试占用槽位，并登记不透明元数据。
// 同时启用 TTL 与排队等待上限；调用方可用同一时刻基准做确定性测试。
func (s *Slot) TryAcquireAt(owner string, meta any, now time.Time) (Lease, bool) {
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
	s.meta = meta
	s.expires = time.Time{}
	s.queuedSince = time.Time{}
	if s.ttl > 0 {
		s.expires = now.Add(s.ttl)
	}
	if s.queueMaxWait > 0 {
		s.queuedSince = now
	}
	return Lease{slot: s, owner: owner, token: s.token}, true
}

// Release 释放该 Lease 持有的槽位；token 不匹配（槽位已被接管或强制回收）时返回 false，
// 绝不误清后来者的占用。
func (l Lease) Release() bool {
	if l.slot == nil || l.token == 0 {
		return false
	}
	return l.slot.Release(l.owner, l.token)
}

// Release 只在当前持有者匹配时释放槽位。
func (s *Slot) Release(owner string, token uint64) bool {
	if s == nil || token == 0 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.held || s.token != token || s.owner != owner {
		return false
	}
	s.clearLocked()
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
	s.clearLocked()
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

// Snapshot 返回槽位当前状态；无锁读取后立即释放锁，供诊断与清理器判断。
func (s *Slot) Snapshot() SlotSnapshot {
	if s == nil {
		return SlotSnapshot{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return SlotSnapshot{Held: s.held, Owner: s.owner, Token: s.token, Meta: s.meta,
		Expires: s.expires, QueuedSince: s.queuedSince}
}

// Valid 判断 owner/token 是否仍是当前有效持有者（未过期）。简单槽位不带 TTL，恒为有效。
func (s *Slot) Valid(owner string, token uint64, now time.Time) bool {
	if s == nil || token == 0 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.held || s.token != token || s.owner != owner {
		return false
	}
	return s.expires.IsZero() || now.Before(s.expires)
}

// Renew 给仍在有效期内的租约续期；已过期或 token 不匹配返回 false，不能靠迟到续租复活。
func (s *Slot) Renew(owner string, token uint64, now time.Time) bool {
	if s == nil || token == 0 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.held || s.token != token || s.owner != owner {
		return false
	}
	if !s.expires.IsZero() && !now.Before(s.expires) {
		return false
	}
	if s.ttl > 0 {
		s.expires = now.Add(s.ttl)
	}
	return true
}

// RenewQueued 给排队等待中的持有者续期：允许已到 TTL 的租约由原持有者续上，
// 但排队总时长超过 queueMaxWait 时返回 false，由清理器按排队超时回收。
func (s *Slot) RenewQueued(owner string, token uint64, now time.Time) bool {
	if s == nil || token == 0 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.held || s.token != token || s.owner != owner {
		return false
	}
	if s.queueMaxWait > 0 && !s.queuedSince.IsZero() && now.Sub(s.queuedSince) >= s.queueMaxWait {
		return false
	}
	if s.ttl > 0 {
		s.expires = now.Add(s.ttl)
	}
	return true
}

// Shorten 把当前租约的截止时间提前，供看门狗给仍能及时收尾的 worker 留出宽限期。
func (s *Slot) Shorten(owner string, token uint64, deadline time.Time) {
	if s == nil || token == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.held || s.token != token || s.owner != owner {
		return
	}
	if s.expires.IsZero() || deadline.Before(s.expires) {
		s.expires = deadline
	}
}

// ReclaimDue 原子回收已到期（或排队超时）的租约，并在清空槽位前执行 beforeRelease，
// 让调用方先撤销关联槽位；回调执行期间槽位锁仍持有，回调不得再调用该槽位方法。
func (s *Slot) ReclaimDue(owner string, token uint64, now time.Time, queueEligible bool,
	beforeRelease func(meta any)) (any, ReclaimReason, bool) {
	if s == nil || token == 0 {
		return nil, ReclaimNone, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.held || s.token != token || s.owner != owner {
		return nil, ReclaimNone, false
	}
	reason := ReclaimNone
	switch {
	case queueEligible && s.queueMaxWait > 0 && !s.queuedSince.IsZero() && now.Sub(s.queuedSince) >= s.queueMaxWait:
		reason = ReclaimQueueTimeout
	case !s.expires.IsZero() && !now.Before(s.expires):
		reason = ReclaimExpired
	default:
		return nil, ReclaimNone, false
	}
	meta := s.meta
	if beforeRelease != nil {
		beforeRelease(meta)
	}
	s.clearLocked()
	return meta, reason, true
}

func (s *Slot) clearLocked() {
	s.held = false
	s.owner = ""
	s.token = 0
	s.meta = nil
	s.expires = time.Time{}
	s.queuedSince = time.Time{}
}
