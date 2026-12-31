package provider

// 平台返回的图片地址（网易云 picUrl / QQ photo 等）不能直接信：
// 这些 JSON 来自上游接口，一旦被投毒或代理被劫持，地址可以指向内网
// （NAS 管理页、路由器、Docker API），服务端照样会去请求，构成 SSRF。
// 这里只放行 http/https 的外网地址，并拒绝本机/内网/链路本地等目标。

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
	"time"
)

// ErrUnsafeURL 表示地址不是可请求的外网 http(s) 资源。
var ErrUnsafeURL = errors.New("地址不是可请求的外网 http(s) 资源")

// dnsGuardTimeout 是 URL 安全校验时单次 DNS 解析的上限。
const dnsGuardTimeout = 3 * time.Second

// CheckExternalURL 校验一个外部地址是否允许服务端请求。
// 域名会解析后逐个检查，任一解析结果是内网/本机就整体拒绝。
func CheckExternalURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("%w：%v", ErrUnsafeURL, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("%w：只允许 http/https（%s）", ErrUnsafeURL, u.Scheme)
	}
	if u.User != nil {
		return fmt.Errorf("%w：地址不能带用户名", ErrUnsafeURL)
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return fmt.Errorf("%w：缺少主机名", ErrUnsafeURL)
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return fmt.Errorf("%w：拒绝本机地址", ErrUnsafeURL)
	}
	if ip := net.ParseIP(host); ip != nil {
		if blockedIP(ip) {
			return fmt.Errorf("%w：拒绝内网/本机地址 %s", ErrUnsafeURL, host)
		}
		return nil
	}
	// 域名必须解析后再判定：攻击者可以用一个公网域名解析到 127.0.0.1。
	ctx, cancel := context.WithTimeout(context.Background(), dnsGuardTimeout)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(addrs) == 0 {
		return fmt.Errorf("%w：无法解析主机 %s", ErrUnsafeURL, host)
	}
	for _, a := range addrs {
		if blockedIP(a.IP) {
			return fmt.Errorf("%w：主机 %s 解析到内网/本机地址", ErrUnsafeURL, host)
		}
	}
	return nil
}

// dialChecked 在拨号内自行解析并逐个校验目标 IP，然后只连校验通过的那个地址。
// 只在校验阶段做 CheckExternalURL 是不够的：校验时解析到公网、拨号时 DNS 再解析
// 到内网（rebinding），请求照样打到内网。这里把「校验的地址」和「连的地址」
// 合成同一次解析，堵住这条缝。
func dialChecked(ctx context.Context, network, addr string) (net.Conn, error) {
	return dialCheckedWithIPv4(ctx, network, addr, false)
}

func dialCheckedWithIPv4(ctx context.Context, network, addr string, preferIPv4 bool) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("%w：地址格式异常", ErrUnsafeURL)
	}
	var ips []net.IP
	if ip := net.ParseIP(host); ip != nil {
		ips = []net.IP{ip}
	} else {
		rctx, cancel := context.WithTimeout(ctx, dnsGuardTimeout)
		defer cancel()
		addrs, lerr := net.DefaultResolver.LookupIPAddr(rctx, host)
		if lerr != nil || len(addrs) == 0 {
			return nil, fmt.Errorf("%w：无法解析主机 %s", ErrUnsafeURL, host)
		}
		for _, a := range addrs {
			if blockedIP(a.IP) {
				return nil, fmt.Errorf("%w：主机 %s 解析到内网/本机地址", ErrUnsafeURL, host)
			}
			ips = append(ips, a.IP)
		}
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("%w：拒绝内网/本机地址", ErrUnsafeURL)
	}
	// CDN/双栈经常返回多条地址，第一个不可达不代表整体失败。只连已经校验过
	// 的那批 IP，按顺序尝试，全部失败才返回最后一个错误。
	var lastErr error
	for _, ip := range ips {
		if blockedIP(ip) {
			continue
		}
		dialNet := network
		if preferIPv4 {
			if ip.To4() == nil {
				lastErr = fmt.Errorf("跳过非 IPv4 地址 %s", ip)
				continue
			}
			dialNet = "tcp4"
		}
		conn, derr := providerDialer.DialContext(ctx, dialNet, net.JoinHostPort(ip.String(), port))
		if derr == nil {
			return conn, nil
		}
		lastErr = derr
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, fmt.Errorf("%w：拒绝内网/本机地址", ErrUnsafeURL)
}

// 除 Go 标准库的 loopback/private/link-local/multicast 判定之外，再显式挡掉
// 这些「看起来是公网、实际是内部或保留网段」的地址：
//   - 0.0.0.0/8       "this network"，除 0.0.0.0 外的地址在部分系统会被当成本机
//   - 100.64.0.0/10  CGNAT，Tailscale / ZeroTier 默认网段
//   - 192.0.0.0/24    IETF 协议保留（含 192.0.0.192 等特殊用途）
//   - 198.18.0.0/15   基准测试保留
//   - 192.0.2.0/24、198.51.100.0/24、203.0.113.0/24  文档示例网段
//   - 240.0.0.0/4     保留（含 255.255.255.255 以外的 E 类）
//   - 64:ff9b::/96    NAT64，`64:ff9b::a00:1` 实际连的是内网 10.0.0.1
//   - ::/96           IPv4-compatible IPv6，`::127.0.0.1` 等可被系统当成内网 IPv4
//   - 2002::/16       6to4，IPv4 地址嵌在 IPv6 里，同样可指向内网
//   - 2001::/32       Teredo，同上
var blockedNets = func() []*net.IPNet {
	var out []*net.IPNet
	for _, s := range []string{
		"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "198.18.0.0/15",
		"192.0.2.0/24", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4",
		"2001:db8::/32", "64:ff9b::/96", "::/96", "2002::/16", "2001::/32",
	} {
		if _, n, err := net.ParseCIDR(s); err == nil {
			out = append(out, n)
		}
	}
	return out
}()

func blockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsInterfaceLocalMulticast() {
		return true
	}
	for _, n := range blockedNets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}
