package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func NewSessionToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ---------------- 登录防爆破 ----------------
// 同一 IP 10 分钟内错 5 次，就锁 10 分钟（内存计数，重启清零）。
type LoginTry struct {
	Fails int
	First time.Time
	Lock  time.Time
}

var (
	LoginMu   sync.Mutex
	LoginIP   = map[string]*LoginTry{}
	LoginPeer = map[string]*LoginTry{}

	// 登录失败计数只改内存，5 秒合并落盘一次。避免未鉴权请求用大量失败登录
	// 在全局锁内反复序列化整张表、放大磁盘写。
	loginStateDirty bool
	loginFlushTimer *time.Timer
)

const loginStateFlushDelay = 5 * time.Second

type loginStateFile struct {
	IP   map[string]LoginTry `json:"ip"`
	Peer map[string]LoginTry `json:"peer"`
}

func loginStatePath() string {
	return filepath.Join(store.DataDir(), "login-lock.json")
}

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

func TokenEnabled() bool {
	cfg := store.LoadConfig()
	_, has := store.AuthOf(cfg)
	return has
}

// ConfigForClient 去掉口令哈希与第三方凭据再返回给页面。
// 网易云 / QQ Cookie、企业微信 Webhook 都是高价值凭据，一旦页面出现 XSS
// 就会整份被读走；与 SMTP 密码一样做成「只写字段」：GET 只回 *_set 布尔，
// 输入框留空表示保留旧值，只有显式输入新值才覆盖。
func ConfigForClient(cfg core.Obj) core.Obj {
	cp := core.CopyObj(cfg)
	// 监听端口从 port 文件读（部署层配置，不在 config.json 里），
	// 让前端「账号相关」页能看到当前端口。
	cp["listen_port"] = currentListenPort()
	for _, k := range []string{"access_token", "access_token_hash", "setup_code_hash"} {
		delete(cp, k)
	}
	if n, ok := cp["notify"].(core.Obj); ok {
		n2 := core.CopyObj(n)
		n2["email_pass_set"] = core.Str(n2["email_pass"]) != ""
		delete(n2, "email_pass")
		n2["wecom_webhook_set"] = core.Str(n2["wecom_webhook"]) != ""
		delete(n2, "wecom_webhook")
		cp["notify"] = n2
	}
	if c, ok := cp["cookies"].(core.Obj); ok {
		c2 := core.CopyObj(c)
		flags := core.Obj{}
		sizes := core.Obj{}
		for _, k := range []string{"netease", "qq"} {
			s := core.Str(c2[k])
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

// ConfigForViewer 只给只读访客前端启动所需的最小配置，管理员名单、通知、
// Cookie、代理等设置一律不下发。
func ConfigForViewer(cfg core.Obj) core.Obj {
	cp := ConfigForClient(cfg)
	for _, k := range []string{"gateway_admins", "notify", "cookies", "proxy", "trusted_proxies"} {
		delete(cp, k)
	}
	// 代理地址实际存放在 net.proxy（顶层没有 proxy 键，上面的 delete 只是兜底旧配置）。
	// 代理 URL 可能带用户名口令，访客也用不到，这里整条抹掉，只留「是否已配置」。
	if n, ok := cp["net"].(core.Obj); ok {
		n2 := core.CopyObj(n)
		n2["proxy_set"] = core.Str(n2["proxy"]) != ""
		delete(n2, "proxy")
		cp["net"] = n2
	}
	// 音乐目录是 NAS 绝对路径，普通访客只需要浏览曲库，不需要部署目录结构。
	// 保留一个空数组给前端 settings 渲染，另给数量用于显示“已配置 N directories”。
	if dirs := core.ParseStringList(cp["music_dirs"]); len(dirs) > 0 {
		cp["music_dirs_redacted"] = len(dirs)
	}
	cp["music_dirs"] = []interface{}{}
	return cp
}

func CurrentSession(r *http.Request) (session, bool) {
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
	// 绝对上限 30 天，同时 7 天无操作失效。网关 SSO 不签发 Cookie，不受影响。
	if !s.LastSeen.IsZero() && time.Since(s.LastSeen) > SessionIdleTimeout {
		delete(sessions, c.Value)
		return session{}, false
	}
	s.LastSeen = time.Now()
	sessions[c.Value] = s
	return s, true
}

type gatewayCtxKey struct{}

// GatewayIdentity 是网关透传的登录身份。只有请求确实来自 Unix Socket 网关时
// 才信任这些头，局域网直接访问 8899 端口时不能伪造。
type GatewayIdentity struct {
	UserID   string
	UserName string
	IsAdmin  bool
}

func gatewayIdentity(r *http.Request) (GatewayIdentity, bool) {
	trusted, _ := r.Context().Value(gatewayCtxKey{}).(bool)
	if !trusted {
		return GatewayIdentity{}, false
	}
	id := GatewayIdentity{
		UserID:   strings.TrimSpace(r.Header.Get("X-Trim-Userid")),
		UserName: strings.TrimSpace(r.Header.Get("X-Trim-Username")),
	}
	// 飞牛管理员头可能是 "1"/"true"；解析失败一律按普通用户处理。
	if v, err := strconv.ParseBool(strings.TrimSpace(r.Header.Get("X-Trim-Isadmin"))); err == nil {
		id.IsAdmin = v
	}
	return id, id.UserID != "" || id.UserName != ""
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

// RequireWrite 是所有写接口的第一道闸：必须 POST，且必须是管理员（会话登录
// 或网关管理员/白名单）。
//
// 为什么不能只靠 postOnlyAPIs 的路由清单：清单靠人维护，新增写接口时极容易
// 漏掉；一旦漏掉，只读访客用 GET 就能触发整理/重建/删除源文件。把闸门放在
// 处理器入口，写接口自己负责拒绝错误方法，与路由表是否更新无关。
func RequireWrite(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		WriteErrC(w, http.StatusMethodNotAllowed, "method_post_only", "该接口只支持 POST", nil)
		return false
	}
	if GatewayTrusted(r) && !GatewayAdmin(r) {
		WriteErrC(w, http.StatusForbidden, "viewer_forbidden", "只读访客不能执行此操作", nil)
		return false
	}
	if !IsAuthed(r) {
		WriteErrC(w, http.StatusUnauthorized, "auth_required", "请先登录", nil)
		return false
	}
	return true
}

// LoopbackClient 判断请求是否来自本机回环。首次设置码是给「局域网内其他人
// 抢注」设的门槛；本机/网关已经拥有 NAS 控制面权限，不应再被 0600 文件卡住。
func LoopbackClient(r *http.Request) bool {
	// 用 ClientIP 而不是裸 RemoteAddr：可信反代后面的真实客户端可能来自
	// 局域网/公网，即使代理进程在本机回环，也不能因此免设置码。
	ip := net.ParseIP(ClientIP(r))
	return ip != nil && ip.IsLoopback()
}

func IsAuthed(r *http.Request) bool {
	// 飞牛网关已经完成用户认证；普通用户也视为已登录，只是权限降为只读访客。
	// 但网关路径必须真的带 UserID/UserName，不能仅凭“来自网关”就放行。
	if GatewayTrusted(r) {
		_, ok := gatewayIdentity(r)
		return ok
	}
	if !TokenEnabled() {
		return false
	}
	_, ok := CurrentSession(r)
	return ok
}

// MustChangePassword 当前是否还处于「首次登录必须改初始密码」状态。
func MustChangePassword() bool {
	return store.MustChangePassword(store.LoadConfig())
}

type auditStatusWriter struct {
	http.ResponseWriter
	status int
}

func (w *auditStatusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *auditStatusWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(p)
}

func auditUserName(r *http.Request) string {
	if id, ok := gatewayIdentity(r); ok {
		if id.UserName != "" {
			return id.UserName
		}
		return id.UserID
	}
	if s, ok := CurrentSession(r); ok {
		return s.User
	}
	return "-"
}

// auditAction 返回审计记录的中文展示文案和稳定动作码。前端只按动作码判断，
// 中文文案保留给旧记录和旧客户端阅读。
func auditAction(path string) (label, code string) {
	switch path {
	case "/api/config":
		return "保存设置", "config_save"
	case "/api/scan":
		return "启动扫描", "scan_start"
	case "/api/fix":
		return "启动歌词修复", "fix_lyrics_start"
	case "/api/fix/quick":
		return "启动一键修复", "fix_quick_start"
	case "/api/download":
		return "启动歌词匹配", "download_lyrics_start"
	case "/api/verify":
		return "核对歌词内容", "lyrics_verify"
	case "/api/auto":
		return "启动全自动整理", "auto_start"
	case "/api/auto-scrape":
		return "检查新增/变更", "auto_scrape_check"
	case "/api/albums/resolve":
		return "匹配专辑", "album_match"
	case "/api/album/meta/edit":
		return "编辑专辑标签", "album_meta_edit"
	case "/api/album/name":
		return "重命名专辑", "album_rename"
	case "/api/lrc/save":
		return "保存歌词", "lyrics_save"
	case "/api/lrc/offset":
		return "调整歌词偏移", "lyrics_offset"
	case "/api/track/flag", "/api/track/flag-batch":
		return "标记曲目", "track_flag"
	case "/api/candidates/save":
		return "保存匹配候选", "candidate_save"
	case "/api/cache/clear":
		return "清理试听缓存", "play_cache_clear"
	case "/api/cover/gc":
		return "清理封面缓存", "cover_cache_clear"
	case "/api/dirprobe/refresh":
		return "全库目录体检", "dirprobe_refresh"
	case "/api/dirprobe/cancel":
		return "取消目录体检", "dirprobe_cancel"
	case "/api/notify/test":
		return "测试通知", "notify_test"
	case "/api/password":
		return "修改登录信息", "account_change"
	case "/api/update":
		return "检查/执行更新", "update_check"
	case "/api/job/retry":
		return "重试失败项", "job_retry"
	}
	return "写操作", "write_op"
}

func auditDetail(r *http.Request, action, code, target, detail string) {
	if err := store.AppendAudit(action, code, target, auditUserName(r), http.StatusOK, detail); err != nil {
		Logf("WARN", "Failed to write the operation audit log: "+err.Error())
	}
}

// 这些接口在业务成功后自己写带目标的明细，避免同时留下一条笼统的重复记录。
var auditDetailPaths = map[string]bool{
	"/api/job/retry": true,
}

// auditWriteMethod 判断是否应按写操作记审计。除了幂等读方法，PUT/DELETE/PATCH
// 等未来新增的写方法也必须记，不能只盯 POST。
func auditWriteMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return true
}

func RequireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// 飞牛网关已经完成用户认证。普通用户不再直接 403，而是降级为只读访客；
		// 扫描、修复、写歌词、改设置等写操作仍只放行管理员/白名单。
		if GatewayTrusted(r) && !GatewayAdmin(r) && !ViewerReadOnly(r) {
			WriteErrC(w, http.StatusForbidden, "viewer_forbidden", "只读访客不能执行此操作", nil)
			return
		}
		if IsAuthed(r) {
			// 初始密码未修改前只放行改密和退出，其余接口一律拒绝，避免
			// 用户绕过登录页直接调用 API 操作曲库或改配置。
			if MustChangePassword() && r.URL.Path != "/api/password" && r.URL.Path != "/api/logout" {
				WriteErrC(w, http.StatusForbidden, "password_change_required", "首次使用：请先修改初始密码", nil)
				return
			}
			// 所有写操作统一记一条审计；具体业务接口成功后再补目标/明细。
			// 不只看 POST：PUT/DELETE/PATCH 等新增写接口也要留痕。
			if auditWriteMethod(r.Method) {
				sw := &auditStatusWriter{ResponseWriter: w}
				next(sw, r)
				if sw.status == 0 {
					sw.status = http.StatusOK
				}
				if !auditDetailPaths[r.URL.Path] {
					label, code := auditAction(r.URL.Path)
					if err := store.AppendAudit(label, code, "", auditUserName(r), sw.status, ""); err != nil {
						Logf("WARN", "Failed to write the operation audit log: "+err.Error())
					}
				}
				return
			}
			next(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			if !TokenEnabled() {
				WriteErrC(w, http.StatusUnauthorized, "first_setup_required", "请先在登录页完成首次管理员设置", nil)
			} else {
				WriteErrC(w, http.StatusUnauthorized, "auth_required", "请先登录", nil)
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

func GuardedHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		if postOnlyAPIs[r.URL.Path] && r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			WriteErrC(w, http.StatusMethodNotAllowed, "method_post_only", "该接口只支持 POST", nil)
			return
		}
		if !sameOriginWrite(r) {
			WriteErrC(w, http.StatusForbidden, "csrf_rejected", "跨站请求已被拒绝", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}
