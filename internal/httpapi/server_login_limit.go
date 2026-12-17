package httpapi

// 登录限流：失败计数、锁定窗口、按账号与按来源 IP 两条维度。
// 只有这里的 map 是有状态的，其余身份判断都是纯函数。

import (
	"time"
)

func pruneLoginAttempts(m map[string]*LoginTry, now time.Time) {
	for k, v := range m {
		if now.Sub(v.First) > loginWindow && !now.Before(v.Lock) {
			delete(m, k)
		}
	}
}

// evictOldestUnlocked 只淘汰未锁定的最旧条目；若条目都在锁定期，宁可暂时
// 拒绝新来源，也不能通过制造大量账号或来源清掉现有限流记录。
func evictOldestUnlocked(m map[string]*LoginTry, now time.Time) bool {
	oldestKey := ""
	var oldest time.Time
	for k, v := range m {
		if now.Before(v.Lock) {
			continue
		}
		if oldestKey == "" || v.First.Before(oldest) {
			oldestKey, oldest = k, v.First
		}
	}
	if oldestKey == "" {
		return false
	}
	delete(m, oldestKey)
	return true
}

func LoginLockedMap(m map[string]*LoginTry, key string) (time.Duration, bool) {
	LoginMu.Lock()
	defer LoginMu.Unlock()
	now := time.Now()
	pruneLoginAttempts(m, now)
	t := m[key]
	if t == nil {
		if len(m) >= LoginMaxEntries {
			allLocked := true
			for _, attempt := range m {
				if !now.Before(attempt.Lock) {
					allLocked = false
					break
				}
			}
			if allLocked {
				return loginLockFor, true
			}
		}
		return 0, false
	}
	if until := t.Lock.Sub(now); until > 0 {
		return until, true
	}
	return 0, false
}

func LoginFailMap(m map[string]*LoginTry, key string) {
	LoginMu.Lock()
	defer LoginMu.Unlock()
	now := time.Now()
	pruneLoginAttempts(m, now)
	t := m[key]
	if t == nil || now.Sub(t.First) > loginWindow {
		if t == nil && len(m) >= LoginMaxEntries && !evictOldestUnlocked(m, now) {
			return
		}
		t = &LoginTry{First: now}
		m[key] = t
	}
	t.Fails++
	if t.Fails >= LoginMaxFails {
		t.Lock = now.Add(loginLockFor)
		t.Fails = 0
		// 达到锁定阈值是关键状态，立即落盘一次；普通失败才走 5 秒合并。
		loginStateDirty = false
		saveLoginStateLocked()
		return
	}
	scheduleLoginStateSaveLocked()
}

func LoginLocked(key string) (time.Duration, bool) {
	return LoginLockedMap(LoginIP, key)
}

func LoginFail(key string) {
	LoginFailMap(LoginIP, key)
}

func LoginPeerLocked(ip string) (time.Duration, bool) {
	return LoginLockedMap(LoginPeer, ip)
}

func LoginPeerFail(ip string) {
	LoginFailMap(LoginPeer, ip)
}

func loginOKMap(m map[string]*LoginTry, key string) {
	LoginMu.Lock()
	if _, ok := m[key]; ok {
		delete(m, key)
		scheduleLoginStateSaveLocked()
	}
	LoginMu.Unlock()
}

func loginOK(key string) {
	loginOKMap(LoginIP, key)
}

func loginPeerOK(ip string) {
	loginOKMap(LoginPeer, ip)
}

// GatewayUser 保持原有语义：返回网关用户 ID，供诊断/日志使用。
