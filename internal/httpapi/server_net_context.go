package httpapi

// 请求来源上下文：可信代理判定、Cookie 安全属性、客户端 IP 与登录键。
// 这些判断被鉴权中间件和限流共用，单独成文件避免和登录态持久化混在一起。

import (
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"net"
	"net/http"
	"strings"
)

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
	http.SetCookie(w, newSessionCookie(r, name, value, maxAge)) // #nosec G124 -- 字段由 newSessionCookie 完整设置
}

// newSessionCookie 构造统一属性的会话 Cookie，供直接写响应头与 httpkit.Response 共用。
func newSessionCookie(r *http.Request, name, value string, maxAge int) *http.Cookie {
	return &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true,
		Secure: SecureCookie(r), SameSite: http.SameSiteLaxMode, MaxAge: maxAge} // #nosec G124 -- Secure 由 SecureCookie(r) 按请求协议动态决定，HTTP 直连不能强制 true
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
