package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/trimapi"
)

// 开放 API 不可用时（测试环境没有 TRIM_API_TOKEN / 网关 socket），
// 权限校验必须降级放行，不能把用户自己锁在门外。
func TestACLAllowsFailOpenWithoutAPI(t *testing.T) {
	t.Setenv("TRIM_API_TOKEN", "")
	r := httptest.NewRequest(http.MethodGet, "/api/audio?track=1", nil)
	r = r.WithContext(context.WithValue(r.Context(), gatewayCtxKey{}, true))
	r.Header.Set("X-Trim-Userid", "1000")
	if !aclAllows(r, "/vol1/1000/音乐/a.flac") {
		t.Fatal("开放 API 不可用时应降级放行")
	}
}

// 非网关请求（本地直连/局域网端口）不参与该校验，沿用应用自身身份。
func TestACLAllowsSkipsNonGateway(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/api/audio?track=1", nil)
	if !aclAllows(r, "/vol1/1000/音乐/a.flac") {
		t.Fatal("非网关请求不应被 ACL 校验拦截")
	}
}

// 飞牛管理员不应被 checkUserACL 的误报拦截；普通用户仍按接口结果拦截。
func TestACLAllowsAdminBypassAndUserDeny(t *testing.T) {
	oldAvailable, oldCheck := trimAPIAvailable, checkUserACL
	trimAPIAvailable = func() bool { return true }
	checkUserACL = func(uid int, paths []string) ([]trimapi.ACL, error) {
		return []trimapi.ACL{{Path: paths[0], Readable: false}}, nil
	}
	defer func() { trimAPIAvailable, checkUserACL = oldAvailable, oldCheck }()

	adminReq := httptest.NewRequest(http.MethodGet, "/api/lyrics?track=1", nil)
	adminReq = adminReq.WithContext(context.WithValue(adminReq.Context(), gatewayCtxKey{}, true))
	adminReq.Header.Set("X-Trim-Userid", "1000")
	adminReq.Header.Set("X-Trim-Isadmin", "true")
	if !aclAllows(adminReq, "/vol1/1000/音乐/a.flac") {
		t.Fatal("网关管理员不应被 checkUserACL 拦截")
	}

	userReq := httptest.NewRequest(http.MethodGet, "/api/lyrics?track=1", nil)
	userReq = userReq.WithContext(context.WithValue(userReq.Context(), gatewayCtxKey{}, true))
	userReq.Header.Set("X-Trim-Userid", "1001")
	if aclAllows(userReq, "/vol1/1000/音乐/a.flac") {
		t.Fatal("普通用户在 checkUserACL 返回不可读时必须被拦截")
	}
}
