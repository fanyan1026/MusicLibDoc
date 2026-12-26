package trimapi

// 飞牛开放 API 客户端的剩余分支：getSharedAccessibleFolders（旧系统不支持、
// 管理员授权目录的兜底来源）、响应解析失败、网络不可达、以及 out=nil 的「只
// 关心成功与否」调用。这些分支在真实 NAS 上分别对应「升级后权限判断全 false」
// 和「socket 掉了但页面只是转圈」两类现象，需要单独断言。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
)

func TestCheckUserACLArgumentGuards(t *testing.T) {
	withFakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("参数非法时不该发出请求")
	})
	if _, err := CheckUserACL(0, []string{"/a.mp3"}); err == nil {
		t.Fatal("uid<=0 应直接报错")
	}
	if _, err := CheckUserACL(1000, nil); err == nil {
		t.Fatal("空路径应直接报错")
	}
}

func TestGetSharedAccessibleFolders(t *testing.T) {
	var gotReq string
	withFakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, r.ContentLength)
		_, _ = r.Body.Read(buf)
		gotReq = string(buf)
		var payload struct {
			ReqID string `json:"reqId"`
		}
		_ = json.Unmarshal(buf, &payload)
		_, _ = fmt.Fprintf(w, `{"reqId":%q,"code":0,"msg":"","data":{"paths":["/vol1/1000/音乐","/vol2/2000/无损"]}}`, payload.ReqID)
	})
	paths, err := GetSharedAccessibleFolders()
	if err != nil {
		t.Fatalf("应成功：%v", err)
	}
	if len(paths) != 2 || paths[0] != "/vol1/1000/音乐" {
		t.Fatalf("目录解析不对：%+v", paths)
	}
	// 请求体必须带 req 与 appName，网关按这两个字段路由；拼错就静默 200 空数据。
	if !strings.Contains(gotReq, `"req":"trim.file.getSharedAccessibleFolders"`) {
		t.Fatalf("请求体缺少 req：%s", gotReq)
	}
	if !strings.Contains(gotReq, `"appName":"MusicLibDoc"`) || !strings.Contains(gotReq, `"reqId":"`) {
		t.Fatalf("请求体缺少 appName/reqId：%s", gotReq)
	}
}

func TestCallUnknownRequestIsBusinessError(t *testing.T) {
	withFakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		writeEchoResponse(w, r, 200001, "unknown req", "null")
	})
	if _, err := GetSharedAccessibleFolders(); err == nil || !strings.Contains(err.Error(), "200001") {
		t.Fatalf("旧系统不支持该接口时应带 code 报错，调用方靠它降级：%v", err)
	}
}

func TestCallInvalidJSONBody(t *testing.T) {
	withFakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`not-json`))
	})
	if _, err := GetSharedAccessibleFolders(); err == nil {
		t.Fatal("响应不是 JSON 时应报错")
	}
}

func TestCallHTTPErrorKeepsSnippet(t *testing.T) {
	withFakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("gateway down"))
	})
	_, err := GetSharedAccessibleFolders()
	if err == nil || !strings.Contains(err.Error(), "502") || !strings.Contains(err.Error(), "gateway down") {
		t.Fatalf("HTTP 错误应带状态码与正文片段：%v", err)
	}
}

func TestCallNilOutIgnoresData(t *testing.T) {
	withFakeGateway(t, func(w http.ResponseWriter, r *http.Request) {
		writeEchoResponse(w, r, 0, "", `{"anything":true}`)
	})
	// out=nil 表示只关心成功与否：data 里是什么都不该影响结果。
	if err := call("trim.file.getSharedAccessibleFolders", map[string]interface{}{}, nil); err != nil {
		t.Fatalf("out=nil 时应成功：%v", err)
	}
}

func TestCallDialFailure(t *testing.T) {
	t.Setenv(envkeys.TrimAPIToken, "test-token")
	oldDial, oldExists := dialFunc, socketExists
	dialFunc = func(context.Context) (net.Conn, error) {
		return nil, errors.New("socket gone")
	}
	socketExists = func() bool { return true }
	t.Cleanup(func() { dialFunc, socketExists = oldDial, oldExists })

	if _, err := CheckUserACL(1000, []string{"/a.mp3"}); err == nil {
		t.Fatal("socket 不可达时应报错，不能静默返回空 ACL（那会被当成「无权」）")
	}
}

func TestClientIsProcessSingleton(t *testing.T) {
	first := client()
	second := client()
	if first != second {
		t.Fatal("client 必须是进程级单例，否则每个 uid 一条空闲连接会耗尽 fd")
	}
	if first.Timeout != trimAPIHTTPTimeout {
		t.Fatalf("超时时间应为 %v，实际 %v", trimAPIHTTPTimeout, first.Timeout)
	}
}

func TestDefaultDialAndSocketCheck(t *testing.T) {
	// 生产用的默认闭包在测试里总是被替换掉，所以这两段一直 0%：
	// socket 不存在时 dialFunc 必须直接报错（而不是拨成一个空连接），
	// socketExists 必须返回 false。真跑一遍默认实现，避免「默认值本身写错」。
	oldDial, oldExists, oldPath := dialFunc, socketExists, SocketPath
	dialFunc = defaultDial
	socketExists = defaultSocketExists
	SocketPath = filepath.Join(t.TempDir(), "no-such-gateway.socket")
	t.Cleanup(func() { dialFunc, socketExists, SocketPath = oldDial, oldExists, oldPath })

	if socketExists() {
		t.Fatal("socket 不存在时该返回 false")
	}
	if _, err := dialFunc(context.Background()); err == nil {
		t.Fatal("socket 不存在时拨号应报错")
	}
}

func TestCallUnavailableAndMarshalError(t *testing.T) {
	t.Setenv(envkeys.TrimAPIToken, "")
	// 没有 token：call 必须在发请求前就返回明确错误，而不是报一个底层拨号错误。
	if err := call("trim.file.checkUserACL", map[string]interface{}{}, nil); err == nil ||
		!strings.Contains(err.Error(), "不可用") {
		t.Fatalf("不可用时应返回「不可用」错误：%v", err)
	}

	// data 里有 json 无法序列化的类型（chan）：报 marshal 错误，不能带着半截请求发出去。
	t.Setenv(envkeys.TrimAPIToken, "test-token")
	socketExists = func() bool { return true }
	if err := call("x", map[string]interface{}{"bad": make(chan int)}, nil); err == nil {
		t.Fatal("data 无法序列化时应报错")
	}
}

func TestNewReqIDIsHex16(t *testing.T) {
	a, b := newReqID(), newReqID()
	if len(a) != 16 || len(b) != 16 {
		t.Fatalf("reqId 应为 8 字节 hex（16 字符）：%q %q", a, b)
	}
	if a == b {
		t.Fatalf("两次生成不应重复：%q", a)
	}
	if _, err := hexDecode(a); err != nil {
		t.Fatalf("reqId 不是合法 hex：%q", a)
	}
}

// hexDecode 只用于断言 newReqID 的字符集。
func hexDecode(s string) ([]byte, error) {
	// 借 encoding/hex 的语义但不想在测试里再加一个 import：手写校验足够。
	for _, c := range s {
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f':
		default:
			return nil, errors.New("非 hex 字符")
		}
	}
	return []byte(s), nil
}
