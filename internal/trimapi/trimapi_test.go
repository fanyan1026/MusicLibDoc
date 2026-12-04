package trimapi

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 用 TCP 回环替代 Unix Socket，验证请求结构、响应解析与错误处理，
// 不依赖 CI 环境是否有 /var/run 下的 gateway socket。
func withFakeGateway(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	addr := strings.TrimPrefix(srv.URL, "http://")
	oldDial, oldExists := dialFunc, socketExists
	dialFunc = func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", addr)
	}
	socketExists = func() bool { return true }
	t.Cleanup(func() { dialFunc, socketExists = oldDial, oldExists })
	t.Setenv("TRIM_API_TOKEN", "test-token")
}

func TestCheckUserACLSuccess(t *testing.T) {
	withFakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("Authorization 头不对：%q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"reqId":"1","code":0,"msg":"","data":[{"path":"/vol2/1000/音乐/a.mp3","readable":true,"writable":false}]}`))
	})
	got, err := CheckUserACL(1000, []string{"/vol2/1000/音乐/a.mp3"})
	if err != nil {
		t.Fatalf("应成功：%v", err)
	}
	if len(got) != 1 || !got[0].Readable || got[0].Path != "/vol2/1000/音乐/a.mp3" {
		t.Fatalf("解析结果不对：%+v", got)
	}
}

func TestCheckUserACLHTTP401(t *testing.T) {
	withFakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"reqId":"1","code":200004,"msg":"Unauthorized","data":null}`))
	})
	_, err := CheckUserACL(1000, []string{"/vol1/1000/音乐/a.flac"})
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("401 应返回带状态码的错误，实际：%v", err)
	}
}

func TestCheckUserACLBusinessError(t *testing.T) {
	withFakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"reqId":"1","code":200003,"msg":"Forbidden","data":null}`))
	})
	_, err := CheckUserACL(1000, []string{"/vol1/1000/音乐/a.flac"})
	if err == nil || !strings.Contains(err.Error(), "200003") {
		t.Fatalf("业务错误应带 code，实际：%v", err)
	}
}

func TestAvailableWithoutToken(t *testing.T) {
	t.Setenv("TRIM_API_TOKEN", "")
	if Available() {
		t.Fatal("没有 token 时不应认为可用")
	}
}
