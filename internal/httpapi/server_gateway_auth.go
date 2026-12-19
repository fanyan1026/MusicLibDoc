package httpapi

// 网关身份与写入来源校验：管理员/只读访客判定、白名单、回环与同源写。
// postOnlyAPIs 是「必须 POST 的路径清单」，和同源校验放在一起便于对照。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"net"
	"net/http"
	"net/url"
	"strings"
)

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
	case "/api/track/spectrum", "/api/track/fullspectrum":
		// 频谱接口会调用 ffmpeg/ffprobe 解码音频并做 FFT，全曲谱面单次要算
		// 1–5 秒且串行占用唯一槽位；只读访客反复请求会拖慢 NAS，不开放。
		return false
	case "/api/sources":
		// 带 probe=1 会并发探测所有歌词源并最长占用 45 秒：属于出网副作用，
		// 与 netprobe 同级，只读访客不能触发；不带 probe 的只读源列表仍放行。
		if strings.TrimSpace(r.URL.Query().Get("probe")) != "" {
			return false
		}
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
	if strings.TrimSpace(r.Header.Get("X-Forwarded-For")) != "" {
		return false
	}
	return true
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
	"/api/candidates":             true,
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
	"/api/job/resume":             true,
	"/api/artist-aliases/suggest": true,
	"/api/cache/clear":            true,
	"/api/lossless":               true,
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
