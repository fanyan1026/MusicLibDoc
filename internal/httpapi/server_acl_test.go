package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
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

