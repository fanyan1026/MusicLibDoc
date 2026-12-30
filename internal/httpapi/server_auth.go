package httpapi

import (
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/auditmeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func NewSessionToken() string {
	return core.RandHex(24)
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

func TokenEnabled() bool {
	return store.AuthEnabled()
}

// configForClient 去掉口令哈希与第三方凭据再返回给页面。
// 网易云 / QQ Cookie、企业微信 Webhook 都是高价值凭据，一旦页面出现 XSS
// 就会整份被读走；与 SMTP 密码一样做成「只写字段」：GET 只回 *_set 布尔，
// 输入框留空表示保留旧值，只有显式输入新值才覆盖。
func configForClient(cfg map[string]any) map[string]any {
	return configForClientInPlace(core.CopyObj(cfg))
}

// configForClientInPlace 与 configForClient 规则一致，但直接改写调用方
// 已经拥有的配置副本：/api/config 读/写响应拿到的本来是一次性副本，
// 不必再做第二次整份深拷贝。
func configForClientInPlace(cp map[string]any) map[string]any {
	// 监听端口展示口径见 listenPortView。
	shownPort, savedPort, restartRequired := listenPortView()
	cp["listen_port"] = shownPort
	cp["listen_port_saved"] = savedPort
	cp["listen_port_restart_required"] = restartRequired
	for _, k := range []string{"access_token", "access_token_hash", "setup_code_hash", "music_dirs_user_set"} {
		delete(cp, k)
	}
	if n, ok := cp["notify"].(map[string]any); ok {
		n2 := core.CopyObj(n)
		n2["email_pass_set"] = core.Str(n2["email_pass"]) != ""
		delete(n2, "email_pass")
		n2["wecom_webhook_set"] = core.Str(n2["wecom_webhook"]) != ""
		delete(n2, "wecom_webhook")
		cp["notify"] = n2
	}
	if c, ok := cp["cookies"].(map[string]any); ok {
		flags := map[string]any{}
		sizes := map[string]any{}
		// 要脱敏的 Cookie 键同样来自注册表（有 Cookie 键的平台才算）。
		// 输出用白名单重建，不直接拷贝原 map：旧版本/插件残留的未注册 Cookie
		// 键也绝不能随 /api/config 回传明文。
		for _, s := range provider.Sources() {
			if s.CookieKey == "" {
				continue
			}
			k := s.CookieKey
			raw := core.Str(c[k])
			flags[k+"_set"] = raw != ""
			// 只回传字符数，绝不回传明文：前端据此显示「已保存（N 字符）」，
			// 让用户能确认 Cookie 确实存上了，又不会把凭据暴露给页面。
			sizes[k] = len([]rune(raw))
		}
		cp["cookies"] = map[string]any{"set": flags, "len": sizes}
	}
	if n, ok := cp["net"].(map[string]any); ok {
		n2 := core.CopyObj(n)
		proxy := core.Str(n2["proxy"])
		n2["proxy_set"] = strings.TrimSpace(proxy) != ""
		// 代理 URL 常带 user:pass，和 Cookie / SMTP 密码一样按只写字段处理。
		delete(n2, "proxy")
		cp["net"] = n2
	}
	return cp
}

// configForViewer 只给只读访客前端启动所需的最小配置，管理员名单、通知、
// Cookie、代理等设置一律不下发。
func configForViewer(cfg map[string]any) map[string]any {
	return configForViewerInPlace(configForClient(cfg))
}

// configForViewerInPlace 接收已经脱敏且归调用方所有的配置副本，
// 访客配置投影可以在其上原地裁剪。
func configForViewerInPlace(cp map[string]any) map[string]any {
	for _, k := range []string{"gateway_admins", "notify", "cookies", "proxy", "trusted_proxies"} {
		delete(cp, k)
	}
	// 代理地址已由 configForClient 按只写字段脱敏（只保留 net.proxy_set）。
	// 音乐目录是 NAS 绝对路径，普通访客只需要浏览曲库，不需要部署目录结构。
	// 保留一个空数组给前端 settings 渲染，另给数量用于显示“已配置 N directories”。
	if dirs := core.ParseStringList(cp["music_dirs"]); len(dirs) > 0 {
		cp["music_dirs_redacted"] = len(dirs)
	}
	cp["music_dirs"] = []interface{}{}
	// 排除目录、允许软链目录同样是 NAS 绝对路径/目录名配置，访客只需空数组占位。
	cp["exclude_dirs"] = []interface{}{}
	cp["allowed_symlink_dirs"] = []interface{}{}
	// LRCLIB 联系邮箱属于用户个人信息，只读访客不需要；保留 app_id 供设置页展示。
	if lr, ok := cp["lrclib"].(map[string]any); ok {
		lr2 := core.CopyObj(lr)
		delete(lr2, "contact")
		cp["lrclib"] = lr2
	}
	// 整理的目标目录/收件箱、自定义 ffmpeg 路径同样是 NAS 绝对路径：访客能
	// 看到就等于把目录结构漏出去，抹掉路径、只留「是否已配置」。
	if o, ok := cp["organize"].(map[string]any); ok {
		o2 := core.CopyObj(o)
		o2["root_set"] = core.Str(o2["root"]) != ""
		o2["inbox_set"] = core.Str(o2["inbox"]) != ""
		o2["ffmpeg_path_set"] = strings.TrimSpace(core.Str(o2["ffmpeg_path"])) != ""
		o2["ffprobe_path_set"] = strings.TrimSpace(core.Str(o2["ffprobe_path"])) != ""
		o2["root"] = ""
		o2["inbox"] = ""
		o2["ffmpeg_path"] = ""
		o2["ffprobe_path"] = ""
		cp["organize"] = o2
	}
	// 自动刮削摘要里保存了底层任务错误原文（可能带数据目录绝对路径），
	// 访客读配置和 /api/auto-scrape 时都不能原样下发。
	if a, ok := cp["auto_scrape"].(map[string]any); ok {
		cp["auto_scrape"] = maskAutoScrapeValue(core.CopyObj(a))
	}
	return cp
}

// maskAutoScrapeValue 递归脱敏自动刮削配置/快照里的自由文本；数字、布尔值原样保留。
func maskAutoScrapeValue(v interface{}) interface{} {
	switch x := v.(type) {
	case string:
		return maskNoteText(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = maskAutoScrapeValue(e)
		}
		return out
	case model.NoteParams:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = maskAutoScrapeValue(e)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = maskAutoScrapeValue(e)
		}
		return out
	case []string:
		out := make([]string, len(x))
		for i, e := range x {
			out[i] = maskNoteText(e)
		}
		return out
	default:
		return v
	}
}

// maskAutoScrapeParts 对自动刮削摘要的分段数组逐项脱敏。返回类型固定为
// []interface{}，调用方不需要对 maskAutoScrapeValue 的 interface{} 结果做类型
// 断言——断言失败就跳过赋值，会把未脱敏原文原样下发给只读访客（fail-open）。
func maskAutoScrapeParts(parts []interface{}) []interface{} {
	out := make([]interface{}, len(parts))
	for i, e := range parts {
		out[i] = maskAutoScrapeValue(e)
	}
	return out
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

// RequireWrite 要求请求是 POST，且不是只读访客。
//
// 它只给「同一路径 GET 读、POST 写」的接口用（/api/config、/api/auto-scrape、
// /api/login）：这些路径不能进 postOnlyAPIs，否则 GET 读也得改成 POST，路由层
// 就不会替它们拦非 POST。纯写接口不调用它，靠 GuardedHandler 按 postOnlyAPIs
// 统一拒绝非 POST，处理器里不再重复一遍方法检查。
//
// 两张表都不靠人眼守：routes_authz_test.go 会解析路由表，要求每条 /api/ 路由
// 都被显式归类，双方法接口的处理器必须自己查 r.Method。
// requireWriteError 把「POST + 非只读访客 + 已登录」的判定返回为结构化错误，
// 所有返回值式写 handler 共用同一套状态码、文案和 Allow 头。
func requireWriteError(r *http.Request) *httpkit.HandlerError {
	if r.Method != http.MethodPost {
		return httpkit.NewHandlerError(http.StatusMethodNotAllowed, "method_post_only", "该接口只支持 POST", nil).
			WithHeader("Allow", "POST")
	}
	if GatewayTrusted(r) && !GatewayAdmin(r) {
		return httpkit.NewHandlerError(http.StatusForbidden, "viewer_forbidden", "只读访客不能执行此操作", nil)
	}
	if !IsAuthed(r) {
		return httpkit.NewHandlerError(http.StatusUnauthorized, "auth_required", "请先登录", nil)
	}
	return nil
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
	return store.ConfigMustChangePassword()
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

// Unwrap/Flush 透传底层 ResponseWriter：SSE、流式下载等长请求需要
// http.ResponseController 或直接类型断言拿到底层连接，包装层不能把它截断。
func (w *auditStatusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *auditStatusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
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

func auditDetail(r *http.Request, action, code, target, detail string) {
	if err := store.AppendAudit(action, code, target, auditUserName(r), http.StatusOK, detail); err != nil {
		store.Logf("WARN", "Failed to write the operation audit log: "+err.Error())
	}
}

// 这些接口在业务成功后自己写带目标的明细，避免同时留下一条笼统的重复记录。
var auditDetailPaths = map[string]bool{
	"/api/job/retry":  true,
	"/api/job/resume": true,
	"/api/lossless":   true,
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
					a := auditmeta.ForPath(r.URL.Path)
					if err := store.AppendAudit(a.Label, a.Code, "", auditUserName(r), sw.status, ""); err != nil {
						store.Logf("WARN", "Failed to write the operation audit log: "+err.Error())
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

// guardResponseWriter 记录响应头是否已经发出：未发出时 handler panic 可以
// 补一个 500 JSON；已经写出部分响应时只能中断连接，不能往半截流里追加 JSON。
// 同时保留 Flusher / ReadFrom / Unwrap，避免破坏试听、下载等流式响应。
type guardResponseWriter struct {
	http.ResponseWriter
	wroteHeader bool
}

func (w *guardResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *guardResponseWriter) WriteHeader(code int) {
	// 1xx 信息头不提交最终响应，后续仍可能写 200/500。
	if code >= 100 && code < 200 {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	w.wroteHeader = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *guardResponseWriter) Write(p []byte) (int, error) {
	w.wroteHeader = true
	return w.ResponseWriter.Write(p)
}

func (w *guardResponseWriter) Flush() {
	w.wroteHeader = true
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *guardResponseWriter) ReadFrom(src io.Reader) (int64, error) {
	w.wroteHeader = true
	if rf, ok := w.ResponseWriter.(io.ReaderFrom); ok {
		return rf.ReadFrom(src)
	}
	return io.Copy(w.ResponseWriter, src)
}

func GuardedHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// handler 崩溃时 net/http 默认只断开/清空响应：未写响应头的请求会
		// 拿到空 200 或网络错误，日志里的栈也对不上哪一次点击。这里记录崩溃栈，
		// 未写响应时补 500 JSON；已写出部分响应时主动中断连接，避免把半截流
		// 当成完整响应。显式 panic(http.ErrAbortHandler) 保持标准库静默语义。
		gw := &guardResponseWriter{ResponseWriter: w}
		defer func() {
			if rec := recover(); rec != nil {
				if rec == http.ErrAbortHandler {
					panic(rec)
				}
				store.Logf("ERROR", fmt.Sprintf("HTTP 处理崩溃 %s %s：%v\n%s",
					r.Method, r.URL.Path, rec, debug.Stack()))
				if gw.wroteHeader {
					panic(http.ErrAbortHandler)
				}
				w.Header().Del("Content-Length")
				WriteErrC(w, http.StatusInternalServerError, "internal_error", "服务内部错误，请查看运行日志", nil)
			}
		}()
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		// 禁止被第三方站点嵌入 iframe 做点击劫持；同源网关路径仍可正常嵌入。
		w.Header().Set("X-Frame-Options", "SAMEORIGIN")
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'self'")
		if postOnlyAPIs[r.URL.Path] && r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			WriteErrC(w, http.StatusMethodNotAllowed, "method_post_only", "该接口只支持 POST", nil)
			return
		}
		// 只读接口统一在路由层拦非 GET/HEAD：与写接口的 postOnlyAPIs 对称，
		// 不依赖每个 handler 自己记得调用 requireGetOnly（此前 POST /api/status
		// 会直接 200，口径与 /api/logs 的 405 不一致）。
		if getOnlyAPIs[r.URL.Path] && r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET")
			WriteErrC(w, http.StatusMethodNotAllowed, "method_get_only", "请用 GET", nil)
			return
		}
		if !sameOriginWrite(r) {
			WriteErrC(w, http.StatusForbidden, "csrf_rejected", "跨站请求已被拒绝", nil)
			return
		}
		next.ServeHTTP(gw, r)
	})
}
