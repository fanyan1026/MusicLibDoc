package main

import (
	"fmt"
	"github.com/fanyan1026/MusicLibDoc/internal/httpapi"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGatewayPrefixRouting(t *testing.T) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s|%s", r.URL.Path, httpapi.GatewayUser(r))
	})
	h := httpapi.WithGatewayPrefix(inner, httpapi.GatewayPrefix)

	req := httptest.NewRequest("GET", httpapi.GatewayPrefix+"/api/health?x=1", nil)
	req.Header.Set("X-Trim-Userid", "1000")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != 200 {
		t.Fatalf("网关路径状态码 = %d", rr.Code)
	}
	if got := rr.Body.String(); got != "/api/health|1000" {
		t.Fatalf("网关路径剥离/身份传递错误：%q", got)
	}

	// 不带斜杠的入口应跳到带斜杠版本，保持前端 API_BASE 计算正确。
	req = httptest.NewRequest("GET", httpapi.GatewayPrefix, nil)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusTemporaryRedirect {
		t.Fatalf("入口重定向状态码 = %d", rr.Code)
	}
	if loc := rr.Header().Get("Location"); loc != httpapi.GatewayPrefix+"/" {
		t.Fatalf("入口重定向 Location = %q", loc)
	}

	// 旧 appName 路径不再属于本应用，必须拒绝。
	req = httptest.NewRequest("GET", "/app/com-ryan-MusicLibDoc/api/health", nil)
	req.Header.Set("X-Trim-Userid", "1000")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("旧应用路径应 404，实际 %d", rr.Code)
	}

	// 代理剥掉前缀后转发 /api 也应可用，不能再把整个请求 404。
	req = httptest.NewRequest("GET", "/api/health", nil)
	req.Header.Set("X-Trim-Userid", "1000")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != 200 || rr.Body.String() != "/api/health|1000" {
		t.Fatalf("无前缀转发失败：%d %q", rr.Code, rr.Body.String())
	}

	// 其他应用的 /app/ 路径必须拒绝。
	req = httptest.NewRequest("GET", "/app/other/", nil)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("其他 /app/ 路径应 404，实际 %d", rr.Code)
	}
}

func TestGatewayPrefixRewritesLoginRedirect(t *testing.T) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/login.html", http.StatusFound)
	})
	h := httpapi.WithGatewayPrefix(inner, httpapi.GatewayPrefix)
	req := httptest.NewRequest("GET", httpapi.GatewayPrefix+"/", nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if loc := rr.Header().Get("Location"); loc != httpapi.GatewayPrefix+"/login.html" {
		t.Fatalf("登录跳转没有补网关前缀：%q", loc)
	}
}

func TestGatewayIdentityFirstUseGoesSetupPage(t *testing.T) {
	h := httpapi.WithGatewayPrefix(httpapi.Handler(webFS), httpapi.GatewayPrefix)

	// 首次使用还没设置管理员凭据：即使飞牛网关注入了用户身份，也不能
	// 直接进主界面再弹设置抽屉，必须先到登录/首次设置页。
	req := httptest.NewRequest("GET", httpapi.GatewayPrefix+"/", nil)
	req.Header.Set("X-Trim-Userid", "1000")
	req.Header.Set("X-Trim-Isadmin", "1")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusFound {
		t.Fatalf("首次使用带管理员身份应跳首次设置页，实际状态码 %d", rr.Code)
	}
	if loc := rr.Header().Get("Location"); loc != httpapi.GatewayPrefix+"/login.html" {
		t.Fatalf("首次设置跳转应带网关前缀，实际 %q", loc)
	}

	// 普通网关用户也允许进入，但首次使用未设置管理员凭据时同样先跳设置页；
	// 设置完成后普通用户进入的是只读访客界面。
	req = httptest.NewRequest("GET", httpapi.GatewayPrefix+"/", nil)
	req.Header.Set("X-Trim-Userid", "2000")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusFound || rr.Header().Get("Location") != httpapi.GatewayPrefix+"/login.html" {
		t.Fatalf("普通网关用户首次使用应跳设置页，实际状态码 %d，Location %q", rr.Code, rr.Header().Get("Location"))
	}

	// 登录页本身必须可打开，否则网关内首次设置无法完成。
	req = httptest.NewRequest("GET", httpapi.GatewayPrefix+"/login.html", nil)
	req.Header.Set("X-Trim-Userid", "1000")
	req.Header.Set("X-Trim-Isadmin", "1")
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != 200 {
		t.Fatalf("网关内登录页应可访问，实际状态码 %d", rr.Code)
	}

	// 走网关前缀但没有飞牛身份头：不能当成已登录，回登录页而不是直接进首页。
	req = httptest.NewRequest("GET", httpapi.GatewayPrefix+"/", nil)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusFound || rr.Header().Get("Location") != httpapi.GatewayPrefix+"/login.html" {
		t.Fatalf("网关路径缺少身份头应跳登录页，实际状态码 %d，Location %q", rr.Code, rr.Header().Get("Location"))
	}

	// 不经网关的直连根路径且未登录，仍应跳登录页。
	direct := httpapi.Handler(webFS)
	req = httptest.NewRequest("GET", "/", nil)
	rr = httptest.NewRecorder()
	direct.ServeHTTP(rr, req)
	if rr.Code != http.StatusFound {
		t.Fatalf("直连未登录应跳登录页，实际状态码 %d", rr.Code)
	}
}
