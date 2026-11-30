package main

import (
	"crypto/rand"
	"encoding/hex"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

func newSessionToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ---------------- 登录防爆破 ----------------
// 同一 IP 10 分钟内错 5 次，就锁 10 分钟（内存计数，重启清零）。
type loginTry struct {
	fails int
	first time.Time
	lock  time.Time
}

var (
	loginMu sync.Mutex
	loginIP = map[string]*loginTry{}
)

const (
	loginWindow   = 10 * time.Minute
	loginMaxFails = 5
	loginLockFor  = 10 * time.Minute
)

// trustedProxy 判断直连方是否是允许代传 X-Forwarded-For 的代理。
// 默认只信本机回环；Docker 网桥等可信反代需要在 config.json 里显式写
// trusted_proxies（IP 或 CIDR 数组）。绝不能按 IsPrivate() 放信任：
// 局域网直连的任意客户端也属于内网，伪造 XFF 即可绕过登录失败锁定。
func trustedProxy(peer net.IP) bool {
	if peer == nil {
		return false
	}
	if peer.IsLoopback() {
		return true
	}
	cfg := loadConfig()
	list, _ := cfg["trusted_proxies"].([]interface{})
	for _, v := range list {
		s, ok := v.(string)
		if !ok {
			continue
		}
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if ip := net.ParseIP(s); ip != nil && ip.Equal(peer) {
			return true
		}
		if _, cidr, err := net.ParseCIDR(s); err == nil && cidr.Contains(peer) {
			return true
		}
	}
	return false
}

// trustedProxyPeer 判断直连方（RemoteAddr）是否为可信代理。
func trustedProxyPeer(r *http.Request) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		host = strings.TrimSpace(r.RemoteAddr)
	}
	return trustedProxy(net.ParseIP(host))
}

// trustedProxyForwardedHTTPS 只在直连方是可信代理时才采信 X-Forwarded-Proto。
// 直接访问 8899 的客户端可以伪造该头让登录 Cookie 带上 Secure，之后自己的
// HTTP 请求不再携带该 Cookie，表现为「登录成功后立刻掉登录」，很难排查。
func trustedProxyForwardedHTTPS(r *http.Request) bool {
	if !trustedProxyPeer(r) {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		// Unix Socket 连接没有 host:port 格式，RemoteAddr 通常是空串或 socket path。
		// 从飞牛网关过来的 Socket 请求会带网关的 ctx 标记，此时 clientIP 没什么用
		// （网关已做鉴权），但为了不让所有 Unix Socket 请求被当成同一个 IP 限流，
		// 这里返回 "gateway" 占位字符串，让 loginLocked 的 key 退化为纯账号维度。
		if strings.TrimSpace(r.RemoteAddr) == "" {
			return "gateway"
		}
		// 非 Unix Socket 的非标准 RemoteAddr（理论上不会出现在 Go net/http）：
		// 再尝试一次纯 ParseIP，如果也失败，返回原始串（至少不同地址不会碰撞）。
		host = strings.TrimSpace(r.RemoteAddr)
		if strings.HasPrefix(host, "unix") {
			return "gateway"
		}
	}
	peer := net.ParseIP(host)
	if peer == nil || !trustedProxy(peer) {
		return host
	}
	xff := r.Header.Get("X-Forwarded-For")
	if xff == "" {
		return host
	}
	// 从右往左跳过所有可信代理，取第一跳不可信地址，避免伪造链里的任意值。
	parts := strings.Split(xff, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		ip := net.ParseIP(strings.TrimSpace(parts[i]))
		if ip == nil || trustedProxy(ip) {
			continue
		}
		return ip.String()
	}
	return host
}

func loginLocked(ip string) (time.Duration, bool) {
	loginMu.Lock()
	defer loginMu.Unlock()
	t := loginIP[ip]
	if t == nil {
		return 0, false
	}
	if until := time.Until(t.lock); until > 0 {
		return until, true
	}
	if time.Since(t.first) > loginWindow {
		delete(loginIP, ip)
	}
	return 0, false
}

func loginFail(ip string) {
	loginMu.Lock()
	defer loginMu.Unlock()
	t := loginIP[ip]
	if t == nil || time.Since(t.first) > loginWindow {
		t = &loginTry{first: time.Now()}
		loginIP[ip] = t
	}
	t.fails++
	if t.fails >= loginMaxFails {
		t.lock = time.Now().Add(loginLockFor)
		t.fails = 0
	}
	// 顺手清理过期条目，避免 map 无限涨
	if len(loginIP) > 4096 {
		for k, v := range loginIP {
			if time.Since(v.first) > loginWindow && time.Until(v.lock) <= 0 {
				delete(loginIP, k)
			}
		}
	}
}

func loginOK(ip string) {
	loginMu.Lock()
	delete(loginIP, ip)
	loginMu.Unlock()
}

func tokenEnabled() bool {
	cfg := loadConfig()
	_, has := authOf(cfg)
	return has
}

// configForClient 去掉口令哈希与第三方凭据再返回给页面。
// 网易云 / QQ Cookie、企业微信 Webhook 都是高价值凭据，一旦页面出现 XSS
// 就会整份被读走；与 SMTP 密码一样做成「只写字段」：GET 只回 *_set 布尔，
// 输入框留空表示保留旧值，只有显式输入新值才覆盖。
func configForClient(cfg Obj) Obj {
	cp := copyObj(cfg)
	for _, k := range []string{"access_token", "access_token_hash", "setup_code_hash"} {
		delete(cp, k)
	}
	if n, ok := cp["notify"].(Obj); ok {
		n2 := copyObj(n)
		n2["email_pass_set"] = str(n2["email_pass"]) != ""
		delete(n2, "email_pass")
		n2["wecom_webhook_set"] = str(n2["wecom_webhook"]) != ""
		delete(n2, "wecom_webhook")
		cp["notify"] = n2
	}
	if c, ok := cp["cookies"].(Obj); ok {
		c2 := copyObj(c)
		flags := Obj{}
		sizes := Obj{}
		for _, k := range []string{"netease", "qq"} {
			s := str(c2[k])
			flags[k+"_set"] = s != ""
			// 只回传字符数，绝不回传明文：前端据此显示「已保存（N 字符）」，
			// 让用户能确认 Cookie 确实存上了，又不会把凭据暴露给页面。
			sizes[k] = len([]rune(s))
			delete(c2, k)
		}
		c2["set"] = flags
		c2["len"] = sizes
		cp["cookies"] = c2
	}
	return cp
}

func currentSession(r *http.Request) (session, bool) {
	c, err := r.Cookie("ld_sess")
	if err != nil {
		return session{}, false
	}
	sessMu.Lock()
	defer sessMu.Unlock()
	s, ok := sessions[c.Value]
	if !ok {
		return session{}, false
	}
	if time.Now().After(s.Expire) {
		delete(sessions, c.Value)
		return session{}, false
	}
	// 固定 7 天且没有空闲超时：Cookie 泄露后可以无限续用。这里加 24 小时空闲失效。
	if !s.LastSeen.IsZero() && time.Since(s.LastSeen) > 24*time.Hour {
		delete(sessions, c.Value)
		return session{}, false
	}
	s.LastSeen = time.Now()
	sessions[c.Value] = s
	return s, true
}

type gatewayCtxKey struct{}

// gatewayUser 只有请求确实来自 Unix Socket 网关时才信任 X-Trim-Userid，
// 避免局域网直接访问 8899 端口时伪造请求头绕过登录。
func gatewayUser(r *http.Request) string {
	trusted, _ := r.Context().Value(gatewayCtxKey{}).(bool)
	if !trusted {
		return ""
	}
	return strings.TrimSpace(r.Header.Get("X-Trim-Userid"))
}

func isAuthed(r *http.Request) bool {
	if gatewayUser(r) != "" {
		return true
	}
	if !tokenEnabled() {
		return false
	}
	_, ok := currentSession(r)
	return ok
}

func requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if isAuthed(r) {
			next(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			if !tokenEnabled() {
				writeErr(w, http.StatusUnauthorized, "请先在登录页完成首次管理员设置")
			} else {
				writeErr(w, http.StatusUnauthorized, "请先登录")
			}
			return
		}
		http.Redirect(w, r, "/login.html", http.StatusFound)
	}
}

// postOnlyAPIs 全是会产生写盘/启动任务/发通知等副作用的接口。
// 之前这些接口 GET 也能触发：顶层导航带上 SameSite=Lax 的会话 Cookie 就能被恶意链接误触。
var postOnlyAPIs = map[string]bool{
	"/api/logout":                 true,
	"/api/password":               true,
	"/api/job/cancel":             true,
	"/api/scan":                   true,
	"/api/fix":                    true,
	"/api/download":               true,
	"/api/verify":                 true,
	"/api/fix/quick":              true,
	"/api/auto":                   true,
	"/api/notify/test":            true,
	"/api/candidates/save":        true,
	"/api/lrc/save":               true,
	"/api/track/flag":             true,
	"/api/track/flag-batch":       true,
	"/api/album/download/preview": true,
	"/api/album/name":             true,
	"/api/albums/resolve":         true,
	"/api/artist-aliases/suggest": true,
	"/api/cache/clear":            true,
}

func guardedHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		if postOnlyAPIs[r.URL.Path] && r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			writeErr(w, http.StatusMethodNotAllowed, "该接口只支持 POST")
			return
		}
		next.ServeHTTP(w, r)
	})
}
