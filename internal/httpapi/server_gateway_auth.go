package httpapi

// 网关身份与写入来源校验：管理员/只读访客判定、白名单、回环与同源写。
// postOnlyAPIs 是「必须 POST 的路径清单」，和同源校验放在一起便于对照。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"net"
	"net/http"
	"net/url"
	"strings"
)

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
	allow := store.LoadConfigSnapshot().GatewayAdmins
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
	case "/api/logs", "/api/audit":
		return false
	case "/api/track/spectrum", "/api/track/fullspectrum":
		// 频谱接口会调用 ffmpeg/ffprobe 解码音频并做 FFT，全曲谱面单次要算
		// 1–5 秒且串行占用唯一槽位；只读访客反复请求会拖慢 NAS，不开放。
		return false
	}
	// 写接口一律不给访客：即使某个处理器漏了 RequireWrite，只要它在写接口清单里，
	// 只读访客也进不去。
	if postOnlyAPIs[r.URL.Path] {
		return false
	}
	return strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/"
}

// LoopbackClient 判断请求是否来自本机回环直连。首次设置码是给「局域网内其他人
// 抢注」设的门槛；本机/网关已经拥有 NAS 控制面权限，不应再被 0600 文件卡住。
//
// 本机身份只认直连 peer（裸 RemoteAddr），不读 X-Forwarded-For：可信代理解析里
// 伪造链全是可信地址时会回退到代理 IP，纯按 ClientIP 判会被绕过。回环 peer 若
// 带了 XFF 头，说明请求经过本机反代转发，真实客户端不在本机，不享受本机免码；
// XFF 仅用于限流，不参与本机身份判定。
func LoopbackClient(r *http.Request) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err != nil {
		host = strings.TrimSpace(r.RemoteAddr)
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return false
	}
	// 常见反代头都表示请求可能被转发：只挡 X-Forwarded-For 会漏掉 RFC 7239
	// Forwarded 与 X-Real-IP，反代只补其中一个头时本机免码就被绕过。
	for _, name := range []string{"X-Forwarded-For", "Forwarded", "X-Real-IP"} {
		for _, v := range r.Header.Values(name) {
			if strings.TrimSpace(v) != "" {
				return false
			}
		}
	}
	return true
}

// apiRouteAccess 是 /api/ 路由的方法准入门。postOnly 会产生写盘/启动任务/
// 发通知/出网等副作用，GET 也能触发会被同源或预取请求误触；getOnly 是纯
// 只读查询；dualMethod 是同一路径 GET 读、POST 写，由处理器检查写分支。
type apiRouteAccess uint8

const (
	apiRoutePostOnly apiRouteAccess = iota
	apiRouteGetOnly
	apiRouteDualMethod
)

type apiRouteMeta struct {
	path   string
	access apiRouteAccess
}

// apiRouteTable 是 /api/ 路由方法分类的唯一事实来源；postOnlyAPIs、
// getOnlyAPIs、apiDualMethodAPIs 均由它派生。新增路由必须在此登记，
// routes_authz_test.go 会把注册路由与本表逐条对照。
var apiRouteTable = []apiRouteMeta{
	// 写接口：必须 POST，避免 GET/预取/跨站链接触发副作用。
	{"/api/logout", apiRoutePostOnly},
	{"/api/password", apiRoutePostOnly},
	{"/api/job/cancel", apiRoutePostOnly},
	{"/api/scan", apiRoutePostOnly},
	{"/api/update", apiRoutePostOnly},
	{"/api/fix", apiRoutePostOnly},
	{"/api/download", apiRoutePostOnly},
	{"/api/verify", apiRoutePostOnly},
	{"/api/fix/quick", apiRoutePostOnly},
	{"/api/auto", apiRoutePostOnly},
	{"/api/notify/test", apiRoutePostOnly},
	{"/api/candidates", apiRoutePostOnly},
	{"/api/candidates/save", apiRoutePostOnly},
	{"/api/lrc/save", apiRoutePostOnly},
	{"/api/lrc/offset", apiRoutePostOnly},
	{"/api/track/flag", apiRoutePostOnly},
	{"/api/track/flag-batch", apiRoutePostOnly},
	{"/api/album/download/preview", apiRoutePostOnly},
	{"/api/album/meta/edit", apiRoutePostOnly},
	{"/api/tracks/tags/edit", apiRoutePostOnly},
	{"/api/album/unmatch", apiRoutePostOnly},
	{"/api/album/name", apiRoutePostOnly},
	{"/api/albums/resolve", apiRoutePostOnly},
	{"/api/job/retry", apiRoutePostOnly},
	{"/api/job/resume", apiRoutePostOnly},
	{"/api/artist-aliases/suggest", apiRoutePostOnly},
	{"/api/cache/clear", apiRoutePostOnly},
	{"/api/lossless", apiRoutePostOnly},
	// 出网副作用：必须使用 POST，避免一张 <img src> 就让管理员浏览器代发
	// 多平台检索/探测；Cookie 体检同样只接受 POST。
	{"/api/album/versions", apiRoutePostOnly},
	{"/api/sources/probe", apiRoutePostOnly},
	{"/api/netprobe", apiRoutePostOnly},
	{"/api/cookie/check", apiRoutePostOnly},
	{"/api/organize/run", apiRoutePostOnly},
	{"/api/organize/one", apiRoutePostOnly},
	{"/api/organize/tags", apiRoutePostOnly},
	{"/api/organize/tags/batch", apiRoutePostOnly},
	{"/api/cue/split", apiRoutePostOnly},
	{"/api/cue/tag", apiRoutePostOnly},
	{"/api/artist-regions/check", apiRoutePostOnly},
	{"/api/artist-regions/forget", apiRoutePostOnly},
	{"/api/artist-regions/manual", apiRoutePostOnly},
	{"/api/intake/revert", apiRoutePostOnly},
	{"/api/intake/forget", apiRoutePostOnly},
	{"/api/intake/mark", apiRoutePostOnly},
	{"/api/intake/move", apiRoutePostOnly},
	{"/api/dirprobe/refresh", apiRoutePostOnly},
	{"/api/dirprobe/cancel", apiRoutePostOnly},
	{"/api/cover/gc", apiRoutePostOnly},
	{"/api/config/restore-corrupt", apiRoutePostOnly},
	// 纯只读接口：路由层统一拒绝非 GET/HEAD。
	{"/api/album/tag/preview", apiRouteGetOnly},
	{"/api/artist-regions", apiRouteGetOnly},
	{"/api/audio", apiRouteGetOnly},
	{"/api/audit", apiRouteGetOnly},
	{"/api/cache", apiRouteGetOnly},
	{"/api/cover", apiRouteGetOnly},
	{"/api/cover/gc/status", apiRouteGetOnly},
	{"/api/cue/list", apiRouteGetOnly},
	{"/api/diag/audio", apiRouteGetOnly},
	{"/api/diag/cover", apiRouteGetOnly},
	{"/api/dirprobe", apiRouteGetOnly},
	{"/api/dirprobe/failed", apiRouteGetOnly},
	{"/api/health", apiRouteGetOnly},
	{"/api/intake/recent", apiRouteGetOnly},
	{"/api/job", apiRouteGetOnly},
	{"/api/jobs", apiRouteGetOnly},
	{"/api/library", apiRouteGetOnly},
	{"/api/library/album", apiRouteGetOnly},
	{"/api/library/stats", apiRouteGetOnly},
	{"/api/library/top-dirs", apiRouteGetOnly},
	{"/api/logs", apiRouteGetOnly},
	{"/api/lrc/edit", apiRouteGetOnly},
	{"/api/lyrics", apiRouteGetOnly},
	{"/api/organize/preview", apiRouteGetOnly},
	{"/api/organize/style", apiRouteGetOnly},
	{"/api/preview", apiRouteGetOnly},
	{"/api/report", apiRouteGetOnly},
	{"/api/scan/skipped", apiRouteGetOnly},
	{"/api/scan/skipped/list", apiRouteGetOnly},
	{"/api/sources", apiRouteGetOnly},
	{"/api/status", apiRouteGetOnly},
	{"/api/track", apiRouteGetOnly},
	{"/api/track/cover", apiRouteGetOnly},
	{"/api/track/fullspectrum", apiRouteGetOnly},
	{"/api/track/spectrum", apiRouteGetOnly},
	{"/api/tracks", apiRouteGetOnly},
	{"/api/tracks/page", apiRouteGetOnly},
	// 双方法接口：GET 读状态，POST 写由处理器自己检查方法。
	{"/api/config", apiRouteDualMethod},
	{"/api/auto-scrape", apiRouteDualMethod},
	{"/api/login", apiRouteDualMethod},
}

var postOnlyAPIs, getOnlyAPIs, apiDualMethodAPIs = buildAPIMethodSets()

func buildAPIMethodSets() (postOnly, getOnly, dual map[string]bool) {
	postOnly = make(map[string]bool)
	getOnly = make(map[string]bool)
	dual = make(map[string]bool)
	for _, meta := range apiRouteTable {
		switch meta.access {
		case apiRoutePostOnly:
			postOnly[meta.path] = true
		case apiRouteGetOnly:
			getOnly[meta.path] = true
		case apiRouteDualMethod:
			dual[meta.path] = true
		}
	}
	return postOnly, getOnly, dual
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
