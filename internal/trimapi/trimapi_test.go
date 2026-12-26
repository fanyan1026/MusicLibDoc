package trimapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// echoReqID 解析请求体里的 reqId，供假网关注入响应；生产客户端会校验响应
// reqId 与请求一致，避免把上一次请求的迟到响应当成当前结果。
func echoReqID(w http.ResponseWriter, r *http.Request) string {
	var req struct {
		ReqID string `json:"reqId"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	return req.ReqID
}

func writeEchoResponse(w http.ResponseWriter, r *http.Request, code int, msg, data string) {
	id := echoReqID(w, r)
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, `{"reqId":%q,"code":%d,"msg":%q,"data":%s}`, id, code, msg, data)
}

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
	t.Cleanup(func() {
		dialFunc, socketExists = oldDial, oldExists
		// client() 是进程级单例，Transport 会把上一个 httptest.Server 的连接留成
		// 空闲连接；下一个用例换端口后，POST 命中旧连接会直接 EOF。每个用例结束
		// 主动关掉空闲连接并重置单例，保证测试之间不共享连接池。
		if sharedClient != nil {
			sharedClient.CloseIdleConnections()
			sharedClient = nil
		}
		clientOnce = sync.Once{}
	})
	t.Setenv("TRIM_API_TOKEN", "test-token")
}

func TestCheckUserACLSuccess(t *testing.T) {
	withFakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("Authorization 头不对：%q", got)
		}
		writeEchoResponse(w, r, 0, "", `[{"path":"/vol2/1000/音乐/a.mp3","readable":true,"writable":false}]`)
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
		writeEchoResponse(w, r, 200003, "Forbidden", "null")
	})
	_, err := CheckUserACL(1000, []string{"/vol1/1000/音乐/a.flac"})
	if err == nil || !strings.Contains(err.Error(), "200003") {
		t.Fatalf("业务错误应带 code，实际：%v", err)
	}
}

// 个别网关在业务错误响应里不回显 reqId：不能把真实错误盖成“reqId 不匹配”。
func TestCheckUserACLBusinessErrorWithoutReqID(t *testing.T) {
	withFakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"code":200003,"msg":"Forbidden","data":null}`))
	})
	_, err := CheckUserACL(1000, []string{"/vol1/1000/音乐/a.flac"})
	if err == nil || !strings.Contains(err.Error(), "200003") || strings.Contains(err.Error(), "reqId") {
		t.Fatalf("错误响应缺少 reqId 时应透出网关错误，实际：%v", err)
	}
}

func TestCheckUserACLRejectsMismatchedReqID(t *testing.T) {
	withFakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"reqId":"stale-request","code":0,"msg":"","data":[{"path":"/vol1/1000/音乐/a.flac","readable":true}]}`))
	})
	_, err := CheckUserACL(1000, []string{"/vol1/1000/音乐/a.flac"})
	if err == nil || !strings.Contains(err.Error(), "reqId") {
		t.Fatalf("响应 reqId 与请求不一致时必须报错，实际：%v", err)
	}
}

func TestCheckUserACLContextCanceled(t *testing.T) {
	withFakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("ctx 已取消时不该发出请求")
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := CheckUserACLContext(ctx, 1000, []string{"/vol1/1000/音乐/a.flac"})
	if err == nil {
		t.Fatal("ctx 已取消时应直接报错")
	}
}

func TestCallRejectsOversizedResponse(t *testing.T) {
	withFakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"reqId":"` + strings.Repeat("x", trimAPIMaxResponseBytes+1) + `"}`))
	})
	_, err := GetSharedAccessibleFolders()
	if err == nil || !strings.Contains(err.Error(), "上限") {
		t.Fatalf("超过响应大小上限时应报错，实际：%v", err)
	}
}

func TestCallCtxNilContext(t *testing.T) {
	withFakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		writeEchoResponse(w, r, 0, "", `{}`)
	})
	//lint:ignore SA1012 验证 callCtx 对 nil ctx 的兼容回落（旧调用方约定）
	if err := callCtx(nil, "trim.file.getSharedAccessibleFolders", map[string]interface{}{}, nil); err != nil {
		t.Fatalf("ctx 为 nil 时应回落到 Background：%v", err)
	}
}

func TestAvailableWithoutToken(t *testing.T) {
	t.Setenv("TRIM_API_TOKEN", "")
	if Available() {
		t.Fatal("没有 token 时不应认为可用")
	}
}
