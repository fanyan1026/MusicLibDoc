package httpapi

// Handler 的路由层此前只有 20%：页面入口的「先改密 / 先登录」两重跳转、
// 版本号注入、410 退场入口、静态资源 304 全在这一段里，且都必须带真实
// interface 才能走到。这里用 fstest.MapFS 造一份最小 web 目录逐条打点。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

const indexHTML = `<!doctype html><html><head><link rel="stylesheet" href="style.css"></head>` +
	`<body><script type="module" src="native/app.mjs"></script></body></html>`

func webFS() fstest.MapFS {
	return fstest.MapFS{
		"web/index.html":        &fstest.MapFile{Data: []byte(indexHTML)},
		"web/login.html":        &fstest.MapFile{Data: []byte("<html>login</html>")},
		"web/style.css":         &fstest.MapFile{Data: []byte("body{}")},
		"web/native/app.mjs":    &fstest.MapFile{Data: []byte("console.log(1)")},
		"web/native/00-i18n.js": &fstest.MapFile{Data: []byte("x")},
		"ui/ui-icon.png":        &fstest.MapFile{Data: []byte("\x89PNG")},
	}
}

// authedEnv 配好管理员凭据，让 TokenEnabled 为真；页面路由用它判断「已登录」。
func authedEnv(t *testing.T) {
	t.Helper()
	httpapiEnv(t)
	cfg := store.LoadConfig()
	store.SetPassword(cfg, "Abcdef123456")
	cfg["must_change_password"] = false
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatalf("保存配置失败：%v", err)
	}
}

func serveWith(fs fstest.MapFS, r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	Handler(fs).ServeHTTP(rec, r)
	return rec
}

// 未登录 / 未设置凭据 / 待改密三种状态都必须先回登录页，不能直接露出主界面。
func TestHandlerPageRedirects(t *testing.T) {
	httpapiEnv(t) // 没有管理员凭据
	fs := webFS()
	if rec := serveWith(fs, newAdminRequest(http.MethodGet, "/", "")); rec.Code != http.StatusFound ||
		!strings.HasSuffix(rec.Header().Get("Location"), "/login.html") {
		t.Fatalf("未设置凭据应跳登录页，实际 %d %q", rec.Code, rec.Header().Get("Location"))
	}

	// 待改密：即使网关管理员已认证，也先回登录页完成改密。
	authedEnv(t)
	cfg := store.LoadConfig()
	cfg["must_change_password"] = true
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if rec := serveWith(fs, newAdminRequest(http.MethodGet, "/", "")); rec.Code != http.StatusFound ||
		!strings.HasSuffix(rec.Header().Get("Location"), "/login.html") {
		t.Fatalf("待改密应跳登录页，实际 %d", rec.Code)
	}

	// 已认证的非管理员网关用户仍可打开页面（写操作在 RequireAuth 拦）。
	// 这里用「局域网未登录」验证另一条：没有凭据也没会话 → 跳登录页。
	if rec := serveWith(fs, httptest.NewRequest(http.MethodGet, "/", nil)); rec.Code != http.StatusFound {
		t.Fatalf("匿名访问首页应 302，实际 %d", rec.Code)
	}
}

// 首页注入版本号与脚本哈希，第二次带 If-None-Match 必须 304。
func TestHandlerIndexVersionAndETag(t *testing.T) {
	authedEnv(t)
	fs := webFS()
	rec := serveWith(fs, newAdminRequest(http.MethodGet, "/", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("首页应 200，实际 %d：%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "native/app.mjs?v=") || !strings.Contains(body, "style.css?v=") {
		t.Fatalf("首页应注入版本号：%s", body)
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-cache") {
		t.Fatalf("首页必须 no-cache，实际 %q", cc)
	}
	tag := rec.Header().Get("ETag")
	if tag == "" {
		t.Fatal("首页必须带 ETag")
	}

	inj := newAdminRequest(http.MethodGet, "/index.html", "")
	inj.Header.Set("If-None-Match", tag)
	if rec2 := serveWith(fs, inj); rec2.Code != http.StatusNotModified {
		t.Fatalf("命中 ETag 应 304，实际 %d", rec2.Code)
	}

	// 没有入口脚本时不能拿空哈希拼版本号。
	nativeMissing := webFS()
	delete(nativeMissing, "web/native/app.mjs")
	rec3 := serveWith(nativeMissing, newAdminRequest(http.MethodGet, "/", ""))
	if rec3.Code != http.StatusOK || strings.Contains(rec3.Body.String(), "?v="+"-") {
		t.Fatalf("缺入口脚本时版本后缀应只有 VERSION：%d %s", rec3.Code, rec3.Body.String())
	}
}

// 已退场的拼接形态入口回 410，静态资源按内容算 ETag 并支持 304。
func TestHandlerStaticAndGonePaths(t *testing.T) {
	authedEnv(t)
	fs := webFS()

	for _, p := range []string{"/classic.html", "/app.js"} {
		rec := serveWith(fs, newAdminRequest(http.MethodGet, p, ""))
		if rec.Code != http.StatusGone {
			t.Errorf("%s 应 410，实际 %d", p, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "已下线") {
			t.Errorf("%s 应说明入口退场：%s", p, rec.Body.String())
		}
	}

	rec := serveWith(fs, newAdminRequest(http.MethodGet, "/login.html", ""))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "login") {
		t.Fatalf("登录页应可匿名打开：%d %s", rec.Code, rec.Body.String())
	}

	mjs := serveWith(fs, newAdminRequest(http.MethodGet, "/native/app.mjs", ""))
	if mjs.Code != http.StatusOK {
		t.Fatalf("脚本应 200，实际 %d", mjs.Code)
	}
	tag := mjs.Header().Get("ETag")
	if tag == "" {
		t.Fatal("脚本必须带内容 ETag")
	}
	again := newAdminRequest(http.MethodGet, "/native/app.mjs", "")
	again.Header.Set("If-None-Match", tag)
	if rec := serveWith(fs, again); rec.Code != http.StatusNotModified {
		t.Fatalf("脚本 ETag 命中应 304，实际 %d", rec.Code)
	}

	icon := serveWith(fs, newAdminRequest(http.MethodGet, "/ui-icon.png", ""))
	if icon.Code != http.StatusOK || icon.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("图标应 200 且为 image/png：%d %q", icon.Code, icon.Header().Get("Content-Type"))
	}

	// 未知 html 页面：已登录也只是文件不存在，不能被当成可写入口。
	if rec := serveWith(fs, newAdminRequest(http.MethodGet, "/不存在.html", "")); rec.Code != http.StatusNotFound {
		t.Fatalf("未知页面应 404，实际 %d", rec.Code)
	}
}

// 健康检查与需要登录的接口在路由层就要区分开。
func TestHandlerRouteGuards(t *testing.T) {
	httpapiEnv(t)
	fs := webFS()

	rec := serveWith(fs, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("健康检查应 200，实际 %d", rec.Code)
	}
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("健康检查应为 JSON：%v", err)
	}
	if body["platform"] != "go" {
		t.Fatalf("健康检查应报平台 go：%v", body["platform"])
	}

	// 更新检查是写操作语义（要落检查结果），GET 先被方法拦下。
	if rec := serveWith(fs, httptest.NewRequest(http.MethodGet, "/api/update", nil)); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET /api/update 应 405，实际 %d", rec.Code)
	}
	// 没有管理员凭据时先要求首设，设置过之后才回 auth_required；两者都是 401。
	if rec := serveWith(fs, httptest.NewRequest(http.MethodPost, "/api/update", nil)); rec.Code != http.StatusUnauthorized {
		t.Errorf("未登录调 /api/update 应 401，实际 %d", rec.Code)
	} else if code := decodeErrCode(t, rec); code != "first_setup_required" && code != "auth_required" {
		t.Errorf("code=%q，应为 first_setup_required 或 auth_required", code)
	}

	// 配置恢复：GET 先被方法拦下，避免误触。
	if rec := serveWith(fs, httptest.NewRequest(http.MethodGet, "/api/config/restore-corrupt", nil)); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET 恢复配置应 405，实际 %d", rec.Code)
	}
	// 非管理员/非回环即使 POST 也拒绝。
	if rec := serveWith(fs, httptest.NewRequest(http.MethodPost, "/api/config/restore-corrupt", nil)); rec.Code != http.StatusForbidden {
		t.Errorf("普通来源恢复配置应 403，实际 %d", rec.Code)
	}
}
