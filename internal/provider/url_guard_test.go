package provider

import (
	"net"
	"testing"
)

func TestCheckExternalURLBlocksInternalTargets(t *testing.T) {
	bad := []string{
		"http://127.0.0.1/admin",
		"http://localhost:8080/",
		"http://192.168.0.50/api",
		"http://10.0.0.1:2375/containers/json",
		"http://[::1]/",
		"http://169.254.169.254/latest/meta-data/",
		"http://[::ffff:127.0.0.1]/",
		"http://[::127.0.0.1]/",
		"http://[::169.254.169.254]/",
		"http://0.0.0.1/",
		"http://[64:ff9b::a00:1]/",
		"http://[2002:0a00:0001::]/",
		"file:///etc/passwd",
		"gopher://127.0.0.1:11211/_stats",
		"http://user:pass@example.com/",
		"//example.com/a",
	}
	for _, u := range bad {
		if err := CheckExternalURL(u); err == nil {
			t.Fatalf("%s 应被拒绝", u)
		}
	}
}

// blockedIP 还覆盖「IPv6 里套内网 IPv4」的表示法：NAT64 / 6to4 / Teredo，
// 这些地址字面看是公网，实际会拨到内网，必须逐条兜住。
func TestBlockedIPReservedAndTransitionNets(t *testing.T) {
	blocked := []string{
		"0.0.0.1", "10.1.2.3", "100.64.0.1", "127.0.0.1", "169.254.1.1",
		"192.168.0.50", "198.18.0.1", "203.0.113.9", "240.0.0.1", "255.255.255.255",
		"::1", "fe80::1", "2001:db8::1", "64:ff9b::a00:1", "2002:0a00:0001::1", "2001:0000::1",
		"::127.0.0.1", "::169.254.169.254", "::ffff:10.0.0.1",
	}
	for _, s := range blocked {
		if ip := net.ParseIP(s); ip == nil || !blockedIP(ip) {
			t.Fatalf("%s 应被判定为禁止地址", s)
		}
	}
	allowed := []string{"1.1.1.1", "8.8.8.8", "104.16.0.1", "2606:4700::1111"}
	for _, s := range allowed {
		if ip := net.ParseIP(s); ip == nil || blockedIP(ip) {
			t.Fatalf("%s 是公网地址，不应被拦", s)
		}
	}
}

func TestNormalizeImgURL(t *testing.T) {
	cases := map[string]string{
		"//y.gtimg.cn/music/photo.jpg":   "https://y.gtimg.cn/music/photo.jpg",
		"http://p1.music.126.net/a.jpg":  "https://p1.music.126.net/a.jpg",
		"https://p1.music.126.net/a.jpg": "https://p1.music.126.net/a.jpg",
	}
	for in, want := range cases {
		if got := normalizeImgURL(in); got != want {
			t.Fatalf("normalizeImgURL(%q)=%q，应为 %q", in, got, want)
		}
	}
}
