package provider

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// CGNAT / 保留网段必须和内网一样被挡掉（审计第五份 minor 1）。
func TestBlockedIPReservedRanges(t *testing.T) {
	cases := []struct {
		ip   string
		want bool
	}{
		{"100.64.1.1", true},
		{"100.127.255.254", true},
		{"192.0.0.8", true},
		{"198.18.0.1", true},
		{"198.19.255.255", true},
		{"192.0.2.1", true},
		{"203.0.113.7", true},
		{"240.0.0.1", true},
		{"2001:db8::1", true},
		{"127.0.0.1", true},
		{"10.0.0.1", true},
		{"8.8.8.8", false},
		{"1.1.1.1", false},
		{"100.63.255.255", false},
	}
	for _, c := range cases {
		if got := blockedIP(net.ParseIP(c.ip)); got != c.want {
			t.Fatalf("blockedIP(%s)=%v，期望 %v", c.ip, got, c.want)
		}
	}
	if !blockedIP(nil) {
		t.Fatal("nil IP 应视为不可拨")
	}
}

// 3xx 不能当成功返回 body，要带上 Location 单独报错（审计第五份 minor 5）。
func TestHttpGetCtxRejectsRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/login", http.StatusFound)
	}))
	defer srv.Close()
	body, err := HttpGetCtx(context.Background(), runtimeFromObj(map[string]any{}), srv.URL+"/api", nil, "")
	if err == nil {
		t.Fatalf("3xx 应报错，实际拿到 %d 字节", len(body))
	}
	if !strings.Contains(err.Error(), "302") || !strings.Contains(err.Error(), "Location") {
		t.Fatalf("错误应包含状态码与 Location: %v", err)
	}
}

// POST 与 GET 同口径：入口 302 到登录页可以被跟随成 200 HTML，让空 Cookie
// 重试与「鉴权失效」判定一起失效。
func TestPostJSONCtxRejectsRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/login", http.StatusFound)
	}))
	defer srv.Close()
	body, err := PostJSONCtx(context.Background(), runtimeFromObj(map[string]any{}), srv.URL+"/api", []byte("{}"), nil, "sid=1")
	if err == nil {
		t.Fatalf("POST 3xx 应报错，实际拿到 %d 字节", len(body))
	}
	if !strings.Contains(err.Error(), "302") || !strings.Contains(err.Error(), "Location") {
		t.Fatalf("错误应包含状态码与 Location: %v", err)
	}
}
