package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestPasswordPolicyError(t *testing.T) {
	for _, pass := range []string{"", "1234567", "密码密码", "abcdefg"} {
		if msg := PasswordPolicyError(pass); msg == "" {
			t.Fatalf("弱密码 %q 应被拒绝", pass)
		}
	}
	if msg := PasswordPolicyError("12345678"); msg != "" {
		t.Fatalf("8 位密码应通过，实际 %q", msg)
	}
	if msg := PasswordPolicyError("密码密码密码密码"); msg != "" {
		t.Fatalf("8 个汉字应通过，实际 %q", msg)
	}
}

func TestCredentialErrorsCarryCodes(t *testing.T) {
	if e := CredentialLengthErrorC(strings.Repeat("u", MaxUsernameBytes+1), "pass"); e == nil || e.Code != "username_too_long" || core.NumOr(e.Params["max"], 0) != MaxUsernameBytes {
		t.Fatalf("用户名超长应带 username_too_long 与上限，实际 %+v", e)
	}
	if e := CredentialLengthErrorC("admin", strings.Repeat("p", MaxPasswordBytes+1)); e == nil || e.Code != "password_too_long" {
		t.Fatalf("密码超长应带 password_too_long，实际 %+v", e)
	}
	if e := PasswordPolicyErrorC("1234567"); e == nil || e.Code != "password_too_short" || core.NumOr(e.Params["min"], 0) != MinPasswordRunes {
		t.Fatalf("弱密码应带 password_too_short 与下限，实际 %+v", e)
	}
}

func TestGatewayAdminIdentity(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	newReq := func(trusted bool, uid, admin string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/api/status", nil)
		r.Header.Set("X-Trim-Userid", uid)
		if admin != "" {
			r.Header.Set("X-Trim-Isadmin", admin)
		}
		if trusted {
			r = r.WithContext(context.WithValue(r.Context(), gatewayCtxKey{}, true))
		}
		return r
	}
	if GatewayAdmin(newReq(false, "1000", "1")) {
		t.Fatal("非网关请求不能凭伪造头成为管理员")
	}
	if !GatewayAdmin(newReq(true, "1000", "1")) {
		t.Fatal("网关透传管理员标记应通过")
	}
	if GatewayAdmin(newReq(true, "1000", "")) {
		t.Fatal("未标记管理员且不在白名单的网关用户不应通过")
	}
	if err := store.UpdateConfig(func(cfg store.Obj) error {
		cfg["gateway_admins"] = []interface{}{"1001"}
		return nil
	}); err != nil {
		t.Fatalf("写入白名单失败：%v", err)
	}
	if !GatewayAdmin(newReq(true, "1001", "")) {
		t.Fatal("gateway_admins 白名单内的用户应通过")
	}
	if !GatewayViewer(newReq(true, "1000", "")) {
		t.Fatal("普通网关用户应降级为只读访客")
	}
	if GatewayViewer(newReq(true, "1000", "1")) {
		t.Fatal("飞牛管理员不应再被标成只读访客")
	}
	if GatewayViewer(newReq(true, "1001", "")) {
		t.Fatal("白名单用户不应被标成只读访客")
	}
	if GatewayViewer(newReq(true, "", "")) {
		t.Fatal("网关请求缺少用户 ID 时不能当成已认证访客")
	}
}

func TestViewerReadOnly(t *testing.T) {
	get := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	if !ViewerReadOnly(get) {
		t.Fatal("普通访客应能读取 /api/status")
	}
	root := httptest.NewRequest(http.MethodGet, "/", nil)
	if !ViewerReadOnly(root) {
		t.Fatal("普通访客应能打开首页")
	}
	write := httptest.NewRequest(http.MethodPost, "/api/scan", nil)
	if ViewerReadOnly(write) {
		t.Fatal("普通访客不能触发扫描")
	}
	logs := httptest.NewRequest(http.MethodGet, "/api/logs", nil)
	if ViewerReadOnly(logs) {
		t.Fatal("普通访客不能读取日志")
	}
}

func TestCanonicalHostPort(t *testing.T) {
	cases := []struct {
		host, scheme, want string
	}{
		{"NAS", "http", "nas:80"},
		{"nas:80", "http", "nas:80"},
		{"NAS:8899", "http", "nas:8899"},
		{"music.example.com", "https", "music.example.com:443"},
		{"[2001:db8::1]", "http", "[2001:db8::1]:80"},
		{"2001:db8::1", "https", "[2001:db8::1]:443"},
	}
	for _, c := range cases {
		if got := canonicalHostPort(c.host, c.scheme); got != c.want {
			t.Fatalf("canonicalHostPort(%q,%q)=%q，应为 %q", c.host, c.scheme, got, c.want)
		}
	}
}

func TestSameOriginWrite(t *testing.T) {
	newReq := func(method, host, origin string) *http.Request {
		r := httptest.NewRequest(method, "http://"+host+"/api/test", nil)
		r.Host = host
		r.RemoteAddr = "203.0.113.9:1234"
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		return r
	}
	if !sameOriginWrite(newReq(http.MethodPost, "NAS:8899", "http://nas:8899")) {
		t.Fatal("大小写不同的同源 POST 被误判")
	}
	if !sameOriginWrite(newReq(http.MethodPost, "nas", "http://nas:80")) {
		t.Fatal("默认 80 端口未归一化")
	}
	if sameOriginWrite(newReq(http.MethodPost, "nas:8899", "http://evil.example")) {
		t.Fatal("跨站 POST 应拒绝")
	}
	if sameOriginWrite(newReq(http.MethodPost, "nas:8899", "null")) {
		t.Fatal("null 来源应拒绝")
	}
	if !sameOriginWrite(newReq(http.MethodPost, "nas:8899", "")) {
		t.Fatal("没有 Origin 的 CLI 请求不应被拦")
	}

	gw := newReq(http.MethodPost, "localhost", "https://music.example.com")
	gw = gw.WithContext(context.WithValue(gw.Context(), gatewayCtxKey{}, true))
	if sameOriginWrite(gw) {
		t.Fatal("网关下跨站且非 JSON 的写请求应拒绝")
	}
	// 前端真实请求：JSON fetch，网关下直接放行（Host 对不上也无所谓）。
	gwJSON := newReq(http.MethodPost, "localhost", "https://music.example.com")
	gwJSON = gwJSON.WithContext(context.WithValue(gwJSON.Context(), gatewayCtxKey{}, true))
	gwJSON.Header.Set("Content-Type", "application/json")
	if !sameOriginWrite(gwJSON) {
		t.Fatal("网关下 JSON 写请求应放行")
	}
	gwJSONHost := newReq(http.MethodPost, "localhost", "https://music.example.com")
	gwJSONHost = gwJSONHost.WithContext(context.WithValue(gwJSONHost.Context(), gatewayCtxKey{}, true))
	gwJSONHost.Header.Set("Content-Type", "application/json")
	gwJSONHost.Header.Set("X-Forwarded-Host", "music.example.com")
	if !sameOriginWrite(gwJSONHost) {
		t.Fatal("网关注入的 X-Forwarded-Host 应被采信")
	}
}

func TestSameOriginWriteTrustedProxyForwardedHost(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8899/api/test", nil)
	r.Host = "127.0.0.1:8899"
	r.RemoteAddr = "127.0.0.1:4567"
	r.Header.Set("Origin", "https://music.example.com")
	r.Header.Set("X-Forwarded-Host", "music.example.com")
	if !sameOriginWrite(r) {
		t.Fatal("可信反代的 X-Forwarded-Host 未被采信")
	}
}

func TestLoopbackClientIgnoresProxyForwardedFor(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8899/", nil)
	r.RemoteAddr = "127.0.0.1:4567"
	r.Header.Set("X-Forwarded-For", "203.0.113.9")
	if LoopbackClient(r) {
		t.Fatal("反代后真实客户端来自外网时不应按回环免设置码")
	}
	r.Header.Del("X-Forwarded-For")
	if !LoopbackClient(r) {
		t.Fatal("直连回环应识别为本机")
	}
}

// 回归：写接口不能靠 GET 触发，也不允许只读访客调用。
// 审计报告的漏洞是 GET /api/organize/run 会直接开始整理（默认删源）。
func TestWriteEndpointsRefuseGETAndViewer(t *testing.T) {
	writePaths := []string{
		"/api/organize/run", "/api/organize/one",
		"/api/cue/split", "/api/cue/tag",
		"/api/artist-regions/check", "/api/artist-regions/forget", "/api/artist-regions/manual",
		"/api/intake/revert", "/api/intake/forget",
		"/api/intake/mark", "/api/intake/move",
		"/api/dirprobe/refresh", "/api/config/restore-corrupt",
		"/api/scan", "/api/fix", "/api/lrc/save", "/api/lossless",
	}
	for _, p := range writePaths {
		if !postOnlyAPIs[p] {
			t.Errorf("%s 是写接口，必须登记在 postOnlyAPIs", p)
		}
		called := false
		h := GuardedHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if called || rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("GET %s 应被 405 拦下，实际 code=%d called=%v", p, rec.Code, called)
		}
	}
}

// 回归：设置页用 GET 拉的只读接口不能被当成写接口，否则页面直接「读取失败」。
func TestReadOnlyEndpointsNotBlocked(t *testing.T) {
	for _, p := range []string{"/api/organize/style", "/api/auto-scrape", "/api/organize/preview"} {
		if postOnlyAPIs[p] {
			t.Errorf("%s 是只读接口，不能被登记进 postOnlyAPIs", p)
		}
		called := false
		h := GuardedHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if !called {
			t.Errorf("GET %s 不应被路由层拦下，实际 code=%d", p, rec.Code)
		}
	}
}

func TestRequireWriteRejectsViewerAndGet(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	getReq := httptest.NewRequest(http.MethodGet, "/api/organize/run", nil)
	rec := httptest.NewRecorder()
	if RequireWrite(rec, getReq) || rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET 应被拒绝，实际 code=%d", rec.Code)
	}

	viewer := httptest.NewRequest(http.MethodPost, "/api/organize/run", nil)
	viewer.Header.Set("X-Trim-Userid", "1000")
	viewer = viewer.WithContext(context.WithValue(viewer.Context(), gatewayCtxKey{}, true))
	rec = httptest.NewRecorder()
	if RequireWrite(rec, viewer) || rec.Code != http.StatusForbidden {
		t.Fatalf("只读访客 POST 应被拒绝，实际 code=%d", rec.Code)
	}

	admin := httptest.NewRequest(http.MethodPost, "/api/organize/run", nil)
	admin.Header.Set("X-Trim-Userid", "1000")
	admin.Header.Set("X-Trim-Isadmin", "1")
	admin = admin.WithContext(context.WithValue(admin.Context(), gatewayCtxKey{}, true))
	rec = httptest.NewRecorder()
	if !RequireWrite(rec, admin) {
		t.Fatalf("网关管理员 POST 应放行，实际 code=%d body=%s", rec.Code, rec.Body.String())
	}
}
