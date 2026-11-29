package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGatewayPrefixRouting(t *testing.T) {
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s|%s", r.URL.Path, gatewayUser(r))
	})
	h := withGatewayPrefix(inner, gatewayPrefix)

	req := httptest.NewRequest("GET", gatewayPrefix+"/api/health?x=1", nil)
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
	req = httptest.NewRequest("GET", gatewayPrefix, nil)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusTemporaryRedirect {
		t.Fatalf("入口重定向状态码 = %d", rr.Code)
	}
	if loc := rr.Header().Get("Location"); loc != gatewayPrefix+"/" {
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
	h := withGatewayPrefix(inner, gatewayPrefix)
	req := httptest.NewRequest("GET", gatewayPrefix+"/", nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if loc := rr.Header().Get("Location"); loc != gatewayPrefix+"/login.html" {
		t.Fatalf("登录跳转没有补网关前缀：%q", loc)
	}
}

func TestGatewayIdentitySkipsAppLogin(t *testing.T) {
	h := withGatewayPrefix(handler(), gatewayPrefix)

	req := httptest.NewRequest("GET", gatewayPrefix+"/", nil)
	req.Header.Set("X-Trim-Userid", "1000")
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != 200 {
		t.Fatalf("带飞牛身份打开首页应直接可用，实际状态码 %d，Location=%q", rr.Code, rr.Header().Get("Location"))
	}

	req = httptest.NewRequest("GET", gatewayPrefix+"/", nil)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusFound {
		t.Fatalf("没有飞牛身份且未登录时应跳登录页，实际状态码 %d", rr.Code)
	}
}
