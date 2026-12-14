package httpapi

// 身份与登录防护：登录失败计数/限流、凭据与密码策略、可信代理与 Cookie 属性、
// 网关身份（管理员/只读访客）、来源校验与客户端 IP 解析。
// 会话发放、鉴权中间件与审计在 server_auth.go。
import (
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// LoadLoginState 在服务启动时恢复锁定记录。之前 LoginIP/LoginPeer 全是进程内
// map，重启一次所有暴力破解锁定就清零；持久化后重启/升级不会给攻击者送窗口。
func LoadLoginState() {
	b, err := os.ReadFile(loginStatePath())
	if err != nil {
		return
	}
	var st loginStateFile
	if json.Unmarshal(b, &st) != nil {
		return
	}
	LoginMu.Lock()
	defer LoginMu.Unlock()
	now := time.Now()
	for k, v := range st.IP {
		if now.Sub(v.First) <= loginWindow || now.Before(v.Lock) {
			cp := v
			LoginIP[k] = &cp
		}
	}
	for k, v := range st.Peer {
		if now.Sub(v.First) <= loginWindow || now.Before(v.Lock) {
			cp := v
			LoginPeer[k] = &cp
		}
	}
}

func saveLoginStateLocked() {
	now := time.Now()
	st := loginStateFile{IP: map[string]LoginTry{}, Peer: map[string]LoginTry{}}
	for k, v := range LoginIP {
		if now.Sub(v.First) <= loginWindow || now.Before(v.Lock) {
			st.IP[k] = *v
		}
	}
	for k, v := range LoginPeer {
		if now.Sub(v.First) <= loginWindow || now.Before(v.Lock) {
			st.Peer[k] = *v
		}
	}
	b, err := json.Marshal(st)
	if err != nil {
		return
	}
	if err := store.AtomicWriteMode(loginStatePath(), string(b), 0o600); err != nil {
		Logf("WARN", "Failed to save login lockout state: "+err.Error())
	}
}

// scheduleLoginStateSaveLocked 调用方必须持有 LoginMu。多次失败登录共用
// 一个 5 秒定时器，把磁盘写从“每次失败一次”压到“每 5 秒最多一次”。
func scheduleLoginStateSaveLocked() {
	loginStateDirty = true
	if loginFlushTimer != nil {
		return
	}
	loginFlushTimer = time.AfterFunc(loginStateFlushDelay, flushLoginState)
}

func flushLoginState() {
	LoginMu.Lock()
	defer LoginMu.Unlock()
	loginFlushTimer = nil
	if !loginStateDirty {
		return
	}
	loginStateDirty = false
	saveLoginStateLocked()
}

const (
	loginWindow     = 10 * time.Minute
	LoginMaxFails   = 5
	loginLockFor    = 10 * time.Minute
	LoginMaxEntries = 4096

	// 直连会话：7 天无操作失效，最多只能用 30 天；网关 SSO 不签发 Cookie，
	// 不受这两个时限影响。
	SessionIdleTimeout = 7 * 24 * time.Hour
	SessionMaxAge      = 30 * 24 * time.Hour

	MaxUsernameBytes = 256
	MaxPasswordBytes = 1024
	// MinPasswordRunes 统一首次设置、正常改密、命令行设置的最小密码长度。
	// 用字符数而不是字节数，避免“密码”这种 2 个汉字（6 字节）被当成 4 位。
	MinPasswordRunes = 8
)

func CredentialLengthError(username, password string) string {
	if e := CredentialLengthErrorC(username, password); e != nil {
		return e.Msg
	}
	return ""
}

// CredentialLengthErrorC 返回带稳定码和上限参数的字段校验错误，供 HTTP 层直接本地化。
func CredentialLengthErrorC(username, password string) *core.AppError {
	if len(username) > MaxUsernameBytes {
		return core.NewAppError("username_too_long", "账号不能超过 256 字节", core.Obj{"max": MaxUsernameBytes})
	}
	if len(password) > MaxPasswordBytes {
		return core.NewAppError("password_too_long", "密码不能超过 1024 字节", core.Obj{"max": MaxPasswordBytes})
	}
	return nil
}

// PasswordPolicyError 校验新密码的最小长度。所有设置/重置密码入口都必须经过这里，
// 防止旧的首设分支或 --reset-auth 留下弱口令。
func PasswordPolicyError(password string) string {
	if e := PasswordPolicyErrorC(password); e != nil {
		return e.Msg
	}
	return ""
}

// PasswordPolicyErrorC 返回带稳定码和长度参数的密码策略错误。
func PasswordPolicyErrorC(password string) *core.AppError {
	if len(password) > MaxPasswordBytes {
		return core.NewAppError("password_too_long", "密码不能超过 1024 字节", core.Obj{"max": MaxPasswordBytes})
	}
	if utf8.RuneCountInString(password) < MinPasswordRunes {
		return core.NewAppError("password_too_short", "密码至少 8 位", core.Obj{"min": MinPasswordRunes})
	}
	return nil
}

// TrustedProxy 判断直连方是否是允许代传 X-Forwarded-For 的代理。
// 默认只信本机回环；Docker 网桥等可信反代需要在 config.json 里显式写
// trusted_proxies（IP 或 CIDR 数组）。绝不能按 IsPrivate() 放信任：
// 局域网直连的任意客户端也属于内网，伪造 XFF 即可绕过登录失败锁定。
func TrustedProxy(peer net.IP) bool {
	if peer == nil {
		return false
	}
	if peer.IsLoopback() {
		return true
	}
	cfg := store.LoadConfig()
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

// TrustedProxyPeer 判断直连方（RemoteAddr）是否为可信代理。
func TrustedProxyPeer(r *http.Request) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		host = strings.TrimSpace(r.RemoteAddr)
	}
	return TrustedProxy(net.ParseIP(host))
}

// TrustedProxyForwardedHTTPS 只在直连方是可信代理时才采信 X-Forwarded-Proto。
// 直接访问 8899 的客户端可以伪造该头让登录 Cookie 带上 Secure，之后自己的
// HTTP 请求不再携带该 Cookie，表现为「登录成功后立刻掉登录」，很难排查。
func TrustedProxyForwardedHTTPS(r *http.Request) bool {
	if !TrustedProxyPeer(r) {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}

// SecureCookie 判断当前请求是否走 HTTPS，决定会话 Cookie 是否带 Secure。
// 反向代理场景依赖可信代理声明的 X-Forwarded-Proto；HTTP 直连保持不带，
// 避免局域网 http://NAS:8899 登录后立刻掉登录。
func SecureCookie(r *http.Request) bool {
	return r.TLS != nil || TrustedProxyForwardedHTTPS(r)
}

// setCookie 统一签发会话 Cookie。Secure 必须跟随当前请求协议：局域网 HTTP
// 直连如果强制 true，浏览器不会回传 Cookie，登录后会立刻掉线。
func setCookie(w http.ResponseWriter, r *http.Request, name, value string, maxAge int) {
	c := &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true,
		Secure: SecureCookie(r), SameSite: http.SameSiteLaxMode, MaxAge: maxAge} // #nosec G124 -- Secure 由 SecureCookie(r) 按请求协议动态决定，HTTP 直连不能强制 true
	http.SetCookie(w, c) // #nosec G124 -- 同上，Cookie 字段已在上一行完整设置
}

// LoginPeerKey 给「来源」限流桶算 key。
//
// 网关模式下所有请求都走 Unix Socket，RemoteAddr 是空的，ClientIP 只能返回
// 常量 "gateway"——用它当桶会让任意一个网关用户连错 5 次就锁死全站登录。
// 网关已经把登录用户放在 X-Trim-Userid 里，拿它做桶才是一人一桶。
func LoginPeerKey(r *http.Request) string {
	ip := ClientIP(r)
	if ip != "gateway" {
		return ip
	}
	if uid := strings.TrimSpace(r.Header.Get("X-Trim-Userid")); uid != "" {
		return "gw:" + uid
	}
	return ip
}

func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		// Unix Socket 连接没有 host:port 格式，RemoteAddr 通常是空串或 socket path。
		// 从飞牛网关过来的 Socket 请求会带网关的 ctx 标记，此时 ClientIP 没什么用
		// （网关已做鉴权），但为了不让所有 Unix Socket 请求被当成同一个 IP 限流，
		// 这里返回 "gateway" 占位字符串，让 LoginLocked 的 key 退化为纯账号维度。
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
	if peer == nil || !TrustedProxy(peer) {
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
		if ip == nil || TrustedProxy(ip) {
			continue
		}
		return ip.String()
	}
	return host
}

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
func GatewayUser(r *http.Request) string {
	id, _ := gatewayIdentity(r)
	return id.UserID
}

// GatewayAdmin 只放行飞牛管理员或配置里的 gateway_admins 白名单。
// allUsers=true 只影响桌面图标是否可见，不再等于“所有网关用户都是管理员”。
func GatewayAdmin(r *http.Request) bool {
	id, ok := gatewayIdentity(r)
	if !ok {
		return false
	}
	if id.IsAdmin {
		return true
	}
	return gatewayAllowlisted(id)
}

func GatewayTrusted(r *http.Request) bool {
	trusted, _ := r.Context().Value(gatewayCtxKey{}).(bool)
	return trusted
}

// GatewayViewer 是飞牛网关已认证、但不是管理员/白名单的普通用户。
// 飞牛的「设备内所有用户可访问」应当放行浏览，但写操作仍由管理员承担。
func GatewayViewer(r *http.Request) bool {
	id, ok := gatewayIdentity(r)
	return ok && !id.IsAdmin && !gatewayAllowlisted(id)
}

func gatewayAllowlisted(id GatewayIdentity) bool {
	allow := core.ParseStringList(store.LoadConfig()["gateway_admins"])
	for _, v := range allow {
		v = strings.TrimSpace(v)
		if v == "" {
			continue
		}
		if strings.EqualFold(v, id.UserID) || strings.EqualFold(v, id.UserName) {
			return true
		}
	}
	return false
}

// ViewerReadOnly 只放行普通网关用户的只读请求。日志、Cookie 检测和网络探测
// 会暴露路径/凭据状态或产生网络副作用，不向普通访客开放。
func ViewerReadOnly(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	switch r.URL.Path {
	case "/api/logs", "/api/cookie/check", "/api/netprobe", "/api/audit":
		return false
	}
	// 写接口一律不给访客：即使某个处理器漏了 RequireWrite，只要它在写接口清单里，
	// 只读访客也进不去。
	if postOnlyAPIs[r.URL.Path] {
		return false
	}
	return strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/"
}

// LoopbackClient 判断请求是否来自本机回环。首次设置码是给「局域网内其他人
// 抢注」设的门槛；本机/网关已经拥有 NAS 控制面权限，不应再被 0600 文件卡住。
func LoopbackClient(r *http.Request) bool {
	// 用 ClientIP 而不是裸 RemoteAddr：可信反代后面的真实客户端可能来自
	// 局域网/公网，即使代理进程在本机回环，也不能因此免设置码。
	ip := net.ParseIP(ClientIP(r))
	return ip != nil && ip.IsLoopback()
}

// postOnlyAPIs 全是会产生写盘/启动任务/发通知等副作用的接口。
// 之前这些接口 GET 也能触发：顶层导航带上 SameSite=Lax 的会话 Cookie 就能被恶意链接误触。
var postOnlyAPIs = map[string]bool{
	"/api/logout":                 true,
	"/api/password":               true,
	"/api/job/cancel":             true,
	"/api/scan":                   true,
	"/api/update":                 true,
	"/api/fix":                    true,
	"/api/download":               true,
	"/api/verify":                 true,
	"/api/fix/quick":              true,
	"/api/auto":                   true,
	"/api/notify/test":            true,
	"/api/candidates/save":        true,
	"/api/lrc/save":               true,
	"/api/lrc/offset":             true,
	"/api/track/flag":             true,
	"/api/track/flag-batch":       true,
	"/api/album/download/preview": true,
	"/api/album/meta/edit":        true,
	"/api/tracks/tags/edit":       true,
	"/api/album/unmatch":          true,
	"/api/album/name":             true,
	"/api/albums/resolve":         true,
	"/api/job/retry":              true,
	"/api/artist-aliases/suggest": true,
	"/api/cache/clear":            true,
	// 新增写接口：漏在这里就等于给只读访客留了 GET 触发口，必须与处理器里的
	// RequireWrite 双保险。
	"/api/organize/run":           true,
	"/api/organize/one":           true,
	"/api/organize/tags":          true,
	"/api/organize/tags/batch":    true,
	"/api/cue/split":              true,
	"/api/cue/tag":                true,
	"/api/artist-regions/check":   true,
	"/api/artist-regions/forget":  true,
	"/api/artist-regions/manual":  true,
	"/api/intake/revert":          true,
	"/api/intake/forget":          true,
	"/api/intake/mark":            true,
	"/api/intake/move":            true,
	"/api/dirprobe/refresh":       true,
	"/api/dirprobe/cancel":        true,
	"/api/cover/gc":               true,
	"/api/config/restore-corrupt": true,
}

// sameOriginWrite 对写请求做 Origin/Referer 同源校验（AUTH-04）：
// 仅在浏览器确实带来 Origin 或 Referer 且其 host 与 r.Host 不一致时拒绝。
// 不强制要求这些头，避免影响 CLI、脚本与测试。
func sameOriginWrite(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	// 飞牛网关走 Unix Socket，r.Host 常是 localhost/内部地址，而浏览器 Origin
	// 是 NAS 外部域名；网关已经做过用户鉴权，不能再按 Host 字符串误杀所有 POST。
	//
	// 但网关鉴权解决的是「你是谁」，不是「请求从哪来」：跨站页面照样能带着
	// 网关 Cookie 发 POST。本应用前端所有写接口都走 JSON fetch，跨站表单发不出
	// application/json（要预检），所以网关下先要求 JSON 内容类型；非 JSON 的
	// 客户端（curl 等）则必须带能对上 X-Forwarded-Host 的 Origin/Referer。
	gw := GatewayTrusted(r)
	// 本应用前端所有写接口都是 JSON fetch（fetch 必带 Content-Type）；
	// 跨站表单发不出 application/json，跨站 JSON 又要先过 CORS 预检，
	// 所以网关下 JSON 内容类型本身就是一道 CSRF 门槛。
	if gw {
		ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
		if strings.HasPrefix(ct, "application/json") {
			return true
		}
	}
	ref := strings.TrimSpace(r.Header.Get("Origin"))
	if ref == "" {
		ref = strings.TrimSpace(r.Header.Get("Referer"))
	}
	if ref == "" {
		// 网关下的非 JSON 客户端（curl 等）没有来源头，无法判断，拦掉；
		// 直连保持放行以免影响 CLI/脚本/测试。
		return !gw
	}
	u, err := url.Parse(ref)
	if err != nil || u.Host == "" || u.Scheme == "" {
		// "null" 之类的不可解析来源一律视为跨站。
		return false
	}
	origin := canonicalHostPort(u.Host, u.Scheme)

	// 反代常把 Host 改成 upstream（127.0.0.1:8899），真实外部 host 在
	// X-Forwarded-Host；只在直连方是可信代理时采信，避免局域网伪造。
	candidates := []string{r.Host}
	// 网关/反代会把外部域名放在 X-Forwarded-Host；网关下这是官方注入的头，
	// 直连时只在 peer 是可信代理才采信。
	if gw || TrustedProxyPeer(r) {
		if xfh := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); xfh != "" {
			if i := strings.IndexByte(xfh, ','); i >= 0 {
				xfh = xfh[:i]
			}
			candidates = append(candidates, strings.TrimSpace(xfh))
		}
	}
	for _, h := range candidates {
		if h == "" {
			continue
		}
		if canonicalHostPort(h, u.Scheme) == origin {
			return true
		}
	}
	return false
}

// canonicalHostPort 统一 host 的大小写与默认端口，避免
// Origin: https://nas 与 Host: nas:443、或 http://nas 与 Host: nas:80
// 因为写法不同被误判成跨站。
func canonicalHostPort(hostport, scheme string) string {
	hostport = strings.TrimSpace(strings.ToLower(hostport))
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		host = strings.Trim(hostport, "[]")
		port = ""
	}
	host = strings.Trim(host, "[]")
	if port == "" {
		switch strings.ToLower(scheme) {
		case "https":
			port = "443"
		case "http":
			port = "80"
		}
	}
	if port == "" {
		return host
	}
	return net.JoinHostPort(host, port)
}
