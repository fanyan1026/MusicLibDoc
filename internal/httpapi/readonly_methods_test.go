package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
)

// 只读查询接口只接受 GET/HEAD，写方法必须在路由层就被 405 挡下，
// 不能借道进入规划/读取流程（还会被统一审计误记成写操作）。
func TestReadOnlyHandlersRejectWriteMethods(t *testing.T) {
	httpapiEnv(t)
	s := &Server{}
	dirProbe := GuardedHandler(httpkit.Handle(s.dirProbe))
	organizePreview := GuardedHandler(httpkit.Handle(s.organizePreview))
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		rec := httptest.NewRecorder()
		dirProbe.ServeHTTP(rec, newAdminRequest(m, "/api/dirprobe", ""))
		if rec.Code != http.StatusMethodNotAllowed || decodeErrCode(t, rec) != "method_get_only" {
			t.Fatalf("%s /api/dirprobe 应 405 method_get_only，实际 %d：%s", m, rec.Code, rec.Body.String())
		}
		rec = httptest.NewRecorder()
		organizePreview.ServeHTTP(rec, newAdminRequest(m, "/api/organize/preview", `{}`))
		if rec.Code != http.StatusMethodNotAllowed || decodeErrCode(t, rec) != "method_get_only" {
			t.Fatalf("%s /api/organize/preview 应 405 method_get_only，实际 %d：%s", m, rec.Code, rec.Body.String())
		}
	}
	// HEAD 是只读探活：允许通过方法检查。
	for _, m := range []string{http.MethodGet, http.MethodHead} {
		rec := httptest.NewRecorder()
		r := newAdminRequest(m, "/api/dirprobe?consume_warnings=1", "")
		dirProbe.ServeHTTP(rec, r)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s /api/dirprobe 应 200，实际 %d：%s", m, rec.Code, rec.Body.String())
		}
	}
}

// 登录只允许 GET（跳转登录页）与 POST（提交登录），其余方法返回 405。
func TestLoginRejectsOtherMethods(t *testing.T) {
	s := &Server{}
	for _, m := range []string{http.MethodPut, http.MethodDelete, http.MethodPatch} {
		rec := httptest.NewRecorder()
		s.handleLogin(rec, httptest.NewRequest(m, "/api/login", nil))
		if rec.Code != http.StatusMethodNotAllowed || decodeErrCode(t, rec) != "method_get_post_only" {
			t.Fatalf("%s /api/login 应 405 method_get_post_only，实际 %d：%s", m, rec.Code, rec.Body.String())
		}
	}
	rec := httptest.NewRecorder()
	s.handleLogin(rec, httptest.NewRequest(http.MethodGet, "/api/login", nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("GET /api/login 应 302，实际 %d", rec.Code)
	}
}
