package httpapi

// 会话与登录限流（CurrentSession / pruneSessionsLocked / trimSessionsLocked /
// LoadLoginState / flushLoginState / LoginFail* / loginOK*）此前全是 0%：
// 它们只在「登录失败若干次」「会话超时」「重启」这类事件里执行，人工点不出来。
// 任一处写错都是安全回归——锁定不生效等于允许无限爆破，会话不清理等于内存泄漏、
// 或者 7 天不操作还能继续用别人的 Cookie。

import (
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func httpapiEnv(t *testing.T) {
	t.Helper()
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	waitDirCheckIdle(t)
}

// waitDirCheckIdle 注册清理：测试结束、临时目录被删除前，等待保存配置触发的
// 后台新增目录写探测收敛。否则探测可能撞上 t.TempDir 的 RemoveAll 窗口，
// 或失败后把 WARN 日志写进下一个用例的数据目录，造成偶发 directory not empty。
func waitDirCheckIdle(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		if !store.WaitDirCheckIdle(5 * time.Second) {
			t.Errorf("后台目录探测未在 5s 内收敛")
		}
	})
}

func saveSessions(t *testing.T) {
	t.Helper()
	sessMu.Lock()
	old := sessions
	sessions = map[string]session{}
	sessMu.Unlock()
	t.Cleanup(func() {
		sessMu.Lock()
		sessions = old
		sessMu.Unlock()
	})
}

func saveLoginMaps(t *testing.T) {
	t.Helper()
	LoginMu.Lock()
	oldIP, oldPeer := LoginIP, LoginPeer
	LoginIP, LoginPeer = map[string]*LoginTry{}, map[string]*LoginTry{}
	LoginMu.Unlock()
	t.Cleanup(func() {
		LoginMu.Lock()
		LoginIP, LoginPeer = oldIP, oldPeer
		// 清掉 5 秒合并落盘的定时器，避免它在测试结束后才触发、改到别的用例的状态。
		if loginFlushTimer != nil {
			loginFlushTimer.Stop()
			loginFlushTimer = nil
		}
		loginStateDirty = false
		LoginMu.Unlock()
	})
}

func TestNewSessionTokenShape(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 100; i++ {
		tok := NewSessionToken()
		if len(tok) != 48 {
			t.Fatalf("会话令牌应为 24 字节 hex（48 字符），实际 %d：%q", len(tok), tok)
		}
		if strings.Trim(tok, "0123456789abcdef") != "" {
			t.Fatalf("令牌必须是 hex：%q", tok)
		}
		if seen[tok] {
			t.Fatal("令牌重复")
		}
		seen[tok] = true
	}
}

func TestPruneSessionsLockedDropsExpiredAndIdle(t *testing.T) {
	saveSessions(t)
	now := time.Now()
	sessMu.Lock()
	sessions["expired"] = session{User: "a", Expire: now.Add(-time.Minute), LastSeen: now}
	sessions["idle"] = session{User: "b", Expire: now.Add(time.Hour), LastSeen: now.Add(-SessionIdleTimeout - time.Minute)}
	sessions["fresh"] = session{User: "c", Expire: now.Add(time.Hour), LastSeen: now}
	sessions["never-seen"] = session{User: "d", Expire: now.Add(time.Hour)}
	pruneSessionsLocked(now)
	left := len(sessions)
	_, hasExpired := sessions["expired"]
	_, hasIdle := sessions["idle"]
	sessMu.Unlock()

	if left != 2 {
		t.Fatalf("只应保留未过期且未空闲的两条，实际 %d 条", left)
	}
	if hasExpired {
		t.Fatal("已过期会话必须删掉")
	}
	if hasIdle {
		t.Fatal("超过 7 天无操作的会话必须删掉")
	}
}

func TestTrimSessionsLockedEvictsOldest(t *testing.T) {
	saveSessions(t)
	now := time.Now()
	oldest := NewSessionToken()
	sessMu.Lock()
	sessions[oldest] = session{User: "old", Expire: now.Add(time.Hour), LastSeen: now.Add(-48 * time.Hour)}
	for i := 0; i < maxSessions-2; i++ {
		sessions[NewSessionToken()] = session{User: "u", Expire: now.Add(time.Hour), LastSeen: now.Add(time.Duration(i) * time.Second)}
	}
	// 未到上限：不该淘汰
	sessions[NewSessionToken()] = session{User: "u", Expire: now.Add(time.Hour), LastSeen: now}
	if len(sessions) != maxSessions {
		sessMu.Unlock()
		t.Fatalf("构造的会话数异常：%d", len(sessions))
	}
	trimSessionsLocked()
	if _, ok := sessions[oldest]; ok {
		sessMu.Unlock()
		t.Fatal("到达上限时应淘汰最久未使用的那条")
	}
	n := len(sessions)
	sessMu.Unlock()
	if n != maxSessions-1 {
		t.Fatalf("淘汰后应剩 %d 条，实际 %d", maxSessions-1, n)
	}
}

func TestCurrentSessionRejectsBadCookies(t *testing.T) {
	saveSessions(t)
	httpapiEnv(t)
	now := time.Now()
	sessMu.Lock()
	sessions["good"] = session{User: "admin", Expire: now.Add(time.Hour), LastSeen: now}
	sessions["expired"] = session{User: "admin", Expire: now.Add(-time.Minute), LastSeen: now}
	sessions["idle"] = session{User: "admin", Expire: now.Add(time.Hour), LastSeen: now.Add(-SessionIdleTimeout - time.Minute)}
	sessMu.Unlock()

	req := func(token string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/api/status", nil)
		if token != "" {
			r.AddCookie(&http.Cookie{Name: "ld_sess", Value: token})
		}
		return r
	}

	if _, ok := CurrentSession(req("")); ok {
		t.Fatal("没有 Cookie 不该算已登录")
	}
	if _, ok := CurrentSession(req("nope")); ok {
		t.Fatal("不存在的令牌不该算已登录")
	}
	if _, ok := CurrentSession(req("expired")); ok {
		t.Fatal("过期会话不该算已登录")
	}
	if _, ok := CurrentSession(req("idle")); ok {
		t.Fatal("超过 7 天无操作的会话不该算已登录")
	}
	sessMu.Lock()
	_, stillExpired := sessions["expired"]
	_, stillIdle := sessions["idle"]
	sessMu.Unlock()
	if stillExpired || stillIdle {
		t.Fatal("判定失效时应顺手从会话表删掉，否则内存一直涨")
	}
	s, ok := CurrentSession(req("good"))
	if !ok || s.User != "admin" {
		t.Fatalf("有效会话应通过，实际 %+v ok=%v", s, ok)
	}
	sessMu.Lock()
	last := sessions["good"].LastSeen
	sessMu.Unlock()
	if time.Since(last) > time.Minute {
		t.Fatal("每次访问都应刷新 LastSeen，否则活跃用户会被 7 天规则踢掉")
	}
}

func TestLoginLockoutAndReset(t *testing.T) {
	saveLoginMaps(t)
	httpapiEnv(t)
	const ip = "1.2.3.4"
	for i := 0; i < LoginMaxFails; i++ {
		if _, locked := LoginLocked(ip); locked {
			t.Fatalf("第 %d 次失败后不该已经锁定", i+1)
		}
		LoginFail(ip)
	}
	until, locked := LoginLocked(ip)
	if !locked {
		t.Fatal("连续失败达到阈值必须锁定")
	}
	if until <= 0 || until > loginLockFor+time.Second {
		t.Fatalf("锁定时长异常：%v", until)
	}
	// 锁定期间继续失败不应把锁定时长无限拉长
	LoginFail(ip)
	if d, _ := LoginLocked(ip); d > loginLockFor+time.Second {
		t.Fatalf("重复失败不该延长锁定，实际 %v", d)
	}
	// 登录成功后立即解锁
	loginOK(ip)
	if _, locked := LoginLocked(ip); locked {
		t.Fatal("登录成功后必须清掉失败记录")
	}

	// 对端（网关用户名）走另一张表：IP 表锁定不影响对端判定
	LoginMu.Lock()
	LoginIP["peer-x"] = &LoginTry{First: time.Now(), Lock: time.Now().Add(loginLockFor)}
	LoginMu.Unlock()
	if _, locked := LoginPeerLocked("peer-x"); locked {
		t.Fatal("对端判定不该复用 IP 表")
	}
	LoginPeerFail("peer-x")
	if _, locked := LoginPeerLocked("peer-x"); locked {
		t.Fatal("单次失败不该锁定")
	}
	loginPeerOK("peer-x")
	LoginMu.Lock()
	_, exists := LoginPeer["peer-x"]
	LoginMu.Unlock()
	if exists {
		t.Fatal("对端登录成功后必须清掉记录")
	}
	// 清一个本来就不存在的 key 不应 panic
	loginOK("ghost")
}

func TestLoginMapEvictionAndSaturation(t *testing.T) {
	saveLoginMaps(t)
	httpapiEnv(t)
	now := time.Now()
	LoginMu.Lock()
	for i := 0; i < LoginMaxEntries; i++ {
		LoginIP["k"+strconv.Itoa(i)] = &LoginTry{First: now.Add(-5 * time.Minute)}
	}
	LoginMu.Unlock()
	if len(LoginIP) != LoginMaxEntries {
		t.Fatalf("构造的限流表大小异常：%d", len(LoginIP))
	}

	// 表满且存在未锁定条目：淘汰最旧的一条，为新来源腾位
	LoginFailMap(LoginIP, "newcomer")
	LoginMu.Lock()
	n := len(LoginIP)
	_, hasNew := LoginIP["newcomer"]
	LoginMu.Unlock()
	if n > LoginMaxEntries {
		t.Fatalf("限流表不该无上限增长，实际 %d", n)
	}
	if !hasNew {
		t.Fatal("新来源应被记录")
	}

	// 表满且全部处于锁定期：宁可直接拒绝新来源，也不能清掉限流记录
	LoginMu.Lock()
	LoginIP = map[string]*LoginTry{}
	future := now.Add(loginLockFor)
	for i := 0; i < LoginMaxEntries; i++ {
		LoginIP["k"+strconv.Itoa(i)] = &LoginTry{First: now, Lock: future}
	}
	LoginMu.Unlock()
	LoginFailMap(LoginIP, "another")
	LoginMu.Lock()
	_, added := LoginIP["another"]
	size := len(LoginIP)
	LoginMu.Unlock()
	if added {
		t.Fatal("全部锁定时不该给新来源腾位（否则可绕过限流）")
	}
	if size != LoginMaxEntries {
		t.Fatalf("限流记录被意外删减：%d", size)
	}
	if d, locked := LoginLockedMap(LoginIP, "unseen"); !locked || d <= 0 {
		t.Fatalf("表满且全锁时应直接拒绝新来源，实际 d=%v locked=%v", d, locked)
	}
}

func TestLoginStatePersistence(t *testing.T) {
	saveLoginMaps(t)
	httpapiEnv(t)
	now := time.Now()

	// 恢复：窗口内的、仍在锁定期内的都保留；过期且未锁的丢弃
	body := `{"ip":{"fresh":{"Fails":2,"First":"` + now.Add(-time.Minute).Format(time.RFC3339Nano) + `","Lock":"0001-01-01T00:00:00Z"},` +
		`"locked":{"Fails":0,"First":"` + now.Add(-time.Hour).Format(time.RFC3339Nano) + `","Lock":"` + now.Add(time.Minute).Format(time.RFC3339Nano) + `"},` +
		`"stale":{"Fails":3,"First":"` + now.Add(-2*time.Hour).Format(time.RFC3339Nano) + `","Lock":"0001-01-01T00:00:00Z"}},` +
		`"peer":{}}`
	if err := store.AtomicWriteMode(loginStatePath(), body, 0o600); err != nil {
		t.Fatal(err)
	}
	LoadLoginState()
	LoginMu.Lock()
	_, fresh := LoginIP["fresh"]
	_, locked := LoginIP["locked"]
	_, stale := LoginIP["stale"]
	LoginMu.Unlock()
	if !fresh {
		t.Fatal("窗口内的失败记录必须恢复（否则重启给攻击者送窗口）")
	}
	if !locked {
		t.Fatal("仍在锁定期的记录必须恢复")
	}
	if stale {
		t.Fatal("早已过窗口的失败记录应丢弃")
	}

	// 落盘：dirty 时才写，写完文件能被下次启动读回
	LoginMu.Lock()
	loginStateDirty = true
	LoginMu.Unlock()
	flushLoginState()
	b, err := os.ReadFile(loginStatePath())
	if err != nil {
		t.Fatalf("落盘后应存在锁定状态文件：%v", err)
	}
	if !strings.Contains(string(b), "fresh") {
		t.Fatalf("落盘内容应包含当前记录：%s", b)
	}
	if fi, err := os.Stat(loginStatePath()); err == nil && runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		// Windows 上 os.Stat 的权限位恒为 0666（真正生效的是 ACL），这条只在类 Unix 环境校验
		t.Fatalf("锁定状态文件含 IP，权限必须 0600，实际 %o", fi.Mode().Perm())
	}

	// 没有 dirty 时不重复写；文件不存在时 Load 直接返回，不报错也不 panic
	if err := os.Remove(loginStatePath()); err != nil {
		t.Fatal(err)
	}
	LoginMu.Lock()
	loginStateDirty = false
	LoginMu.Unlock()
	flushLoginState()
	LoadLoginState()
}
