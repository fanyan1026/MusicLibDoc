package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/httpapi"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// newAuthTestHandler 准备一个没有管理员凭据的数据目录，并按启动流程生成设置码。
func newAuthTestHandler(t *testing.T) http.Handler {
	t.Helper()
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetLoginAttemptsForTest(t)
	store.EnsureSetupCode()
	return httpapi.Handler(webFS)
}

func TestInitialPasswordMustChangeBeforeUse(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetLoginAttemptsForTest(t)
	pw, created := store.EnsureInitialAuth()
	if !created || pw == "" {
		t.Fatal("首次启动应创建内置 admin 和随机初始密码")
	}
	if !store.MustChangePassword(store.LoadConfig()) {
		t.Fatal("新建凭据后 must_change_password 应为 true")
	}
	h := httpapi.Handler(webFS)

	// 本机回环不再明文返回初始密码，只返回密码文件路径；网关管理员入口
	// 才直接显示。这里验证回环拿不到明文，但能从 0600 文件读到同一密码。
	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var health map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &health); err != nil {
		t.Fatalf("健康检查解析失败：%v", err)
	}
	if health["must_change_password"] != true || health["initial_password"] != "" {
		t.Fatalf("回环不应返回初始密码明文，实际 %#v", health)
	}
	pwFile, _ := health["initial_password_file"].(string)
	if pwFile == "" {
		t.Fatalf("健康检查应返回初始密码文件路径，实际 %#v", health)
	}
	data, err := os.ReadFile(pwFile)
	if err != nil || strings.TrimSpace(string(data)) != pw {
		t.Fatalf("初始密码文件应可读且与生成密码一致：%v %q", err, data)
	}

	// 非网关、非回环的匿名调用方不应拿到部署数据目录路径。
	req = httptest.NewRequest(http.MethodGet, "/api/health", nil)
	req.RemoteAddr = "192.168.0.99:12345"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var anonymous map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &anonymous); err != nil {
		t.Fatalf("匿名健康检查解析失败：%v", err)
	}
	if anonymous["initial_password_file"] != "" {
		t.Fatalf("匿名健康检查不应返回密码文件路径，实际 %#v", anonymous)
	}

	// 未改密前主界面必须回登录页。
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound || !strings.Contains(rec.Header().Get("Location"), "login.html") {
		t.Fatalf("未改密时首页应跳登录页，实际 %d %q", rec.Code, rec.Header().Get("Location"))
	}

	login := postAuthJSON(t, h, "/api/login",
		fmt.Sprintf(`{"username":"admin","password":%q}`, pw), nil)
	if login.Code != 200 {
		t.Fatalf("默认账号初始密码应能登录，实际 %d：%s", login.Code, login.Body.String())
	}
	var loginBody map[string]interface{}
	_ = json.Unmarshal(login.Body.Bytes(), &loginBody)
	if loginBody["must_change_password"] != true {
		t.Fatalf("登录响应应要求改密，实际 %#v", loginBody)
	}
	cookies := login.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("直连登录应签发会话 Cookie")
	}

	// 未改密前除改密/退出外的 API 全部拒绝。
	req = httptest.NewRequest(http.MethodGet, "/api/config", nil)
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("未改密时访问配置接口应 403，实际 %d", rec.Code)
	}

	rec = postAuthJSON(t, h, "/api/password",
		fmt.Sprintf(`{"current_password":%q,"password":"NewStrongPass1"}`, pw), cookies[0])
	if rec.Code != 200 {
		t.Fatalf("首次改密应成功，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if store.MustChangePassword(store.LoadConfig()) {
		t.Fatal("改密后 must_change_password 应被清除")
	}
	if _, err := os.Stat(store.InitialPasswordPath()); !os.IsNotExist(err) {
		t.Fatal("改密后初始密码文件应被删除")
	}

	// 改密会清掉所有旧会话：旧 Cookie 必须失效，不能再拿它进主界面。
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound || !strings.Contains(rec.Header().Get("Location"), "login.html") {
		t.Fatalf("改密后旧会话应失效并跳登录页，实际 %d %q", rec.Code, rec.Header().Get("Location"))
	}
	// 用新密码重新登录后主界面正常进入。
	login = postAuthJSON(t, h, "/api/login", `{"username":"admin","password":"NewStrongPass1"}`, nil)
	if login.Code != 200 {
		t.Fatalf("新密码应能登录，实际 %d：%s", login.Code, login.Body.String())
	}
	cookies = login.Result().Cookies()
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(cookies[0])
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("改密后重新登录，主界面应可进入，实际 %d", rec.Code)
	}
}

func postAuthJSON(t *testing.T, h http.Handler, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func readSetupCodeForTest(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(store.SetupCodePath())
	if err != nil {
		t.Fatalf("读取设置码文件失败：%v", err)
	}
	code := strings.TrimSpace(string(b))
	if code == "" {
		t.Fatal("设置码文件为空")
	}
	return code
}

// setupAdminForTest 用设置码完成首次设置并返回会话 Cookie。
func setupAdminForTest(t *testing.T, h http.Handler, user, pass string) *http.Cookie {
	t.Helper()
	code := readSetupCodeForTest(t)
	body := fmt.Sprintf(`{"username":%q,"password":%q,"setup_code":%q}`, user, pass, code)
	rec := postAuthJSON(t, h, "/api/login", body, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("带正确设置码首设失败：code=%d body=%s", rec.Code, rec.Body.String())
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == "ld_sess" {
			return c
		}
	}
	t.Fatal("首次设置成功但没有签发会话 Cookie")
	return nil
}

func TestFirstSetupRequiresSetupCode(t *testing.T) {
	h := newAuthTestHandler(t)

	// 健康检查只暴露 first_setup 布尔值，绝不能回显设置码。
	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("/api/health = %d", rec.Code)
	}
	var health map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &health); err != nil {
		t.Fatalf("健康检查响应解析失败：%v", err)
	}
	if health["first_setup"] != true {
		t.Fatalf("无凭据时 first_setup 应为 true，得到 %#v", health["first_setup"])
	}
	if strings.Contains(rec.Body.String(), readSetupCodeForTest(t)) {
		t.Fatal("健康检查回显了设置码")
	}

	// 不带设置码：必须拒绝，且不得写入管理员凭据。
	rec = postAuthJSON(t, h, "/api/login", `{"username":"attacker","password":"attacker-pw"}`, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("无设置码首设应返回 403，得到 %d：%s", rec.Code, rec.Body.String())
	}
	if _, has := store.AuthOf(store.LoadConfig()); has {
		t.Fatal("无设置码的首设请求不得写入管理员凭据")
	}
	// 错误设置码同样拒绝。
	rec = postAuthJSON(t, h, "/api/login", `{"username":"attacker","password":"attacker-pw","setup_code":"wrongcode1"}`, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("错误设置码首设应返回 403，得到 %d：%s", rec.Code, rec.Body.String())
	}
	if _, has := store.AuthOf(store.LoadConfig()); has {
		t.Fatal("错误设置码的首设请求不得写入管理员凭据")
	}
}

func TestFirstSetupWithSetupCodeSucceeds(t *testing.T) {
	h := newAuthTestHandler(t)
	setupAdminForTest(t, h, "owner", "owner-pass")

	if _, err := os.Stat(store.SetupCodePath()); !os.IsNotExist(err) {
		t.Fatalf("首设成功后设置码文件应被删除：%v", err)
	}
	cfg := store.LoadConfig()
	user, has := store.AuthOf(cfg)
	if !has || user != "owner" {
		t.Fatalf("首设未写入管理员凭据：user=%q has=%v", user, has)
	}
	if !store.PasswordOK(cfg, "owner-pass") {
		t.Fatal("首设保存的密码无法通过校验")
	}
}

func TestPasswordChangeRequiresCurrentPassword(t *testing.T) {
	h := newAuthTestHandler(t)
	sess := setupAdminForTest(t, h, "owner", "owner-pass")

	rec := postAuthJSON(t, h, "/api/password", `{"username":"owner","password":"new-pass"}`, sess)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("缺 current_password 的改密应返回 403，得到 %d：%s", rec.Code, rec.Body.String())
	}
	cfg := store.LoadConfig()
	if !store.PasswordOK(cfg, "owner-pass") {
		t.Fatal("被拒绝的改密请求不应修改密码")
	}
}

func TestCrossOriginWriteRejected(t *testing.T) {
	h := newAuthTestHandler(t)

	req := httptest.NewRequest(http.MethodPost, "/api/scan", strings.NewReader("{}"))
	req.Header.Set("Origin", "http://evil.example")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("跨站写请求应返回 403，得到 %d：%s", rec.Code, rec.Body.String())
	}

	// 同源写请求照常进入鉴权（未登录 401），不受同源校验影响。
	req = httptest.NewRequest(http.MethodPost, "/api/scan", strings.NewReader("{}"))
	req.Header.Set("Origin", "http://"+req.Host)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("同源写请求应进入鉴权并返回 401，得到 %d", rec.Code)
	}
}

func TestPasswordChangeWithCurrentPasswordSucceeds(t *testing.T) {
	h := newAuthTestHandler(t)
	sess := setupAdminForTest(t, h, "owner", "owner-pass")

	rec := postAuthJSON(t, h, "/api/password",
		`{"username":"owner2","password":"new-pass","current_password":"owner-pass"}`, sess)
	if rec.Code != http.StatusOK {
		t.Fatalf("带正确 current_password 的改密应成功，得到 %d：%s", rec.Code, rec.Body.String())
	}
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("改密响应解析失败：%v", err)
	}
	if body["username"] != "owner2" {
		t.Fatalf("改密响应应回显最终账号名，得到 %#v", body["username"])
	}
	cfg := store.LoadConfig()
	user, has := store.AuthOf(cfg)
	if !has || user != "owner2" {
		t.Fatalf("账号未更新：user=%q has=%v", user, has)
	}
	if !store.PasswordOK(cfg, "new-pass") {
		t.Fatal("新密码无法通过校验")
	}
}
