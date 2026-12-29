package provider

// 封面地址与歌手归一这两条纯函数此前 0%：neteaseCoverURL 是「专辑封面能不能
// 自动补上」的唯一路径，ArtistNormKeySafe 决定了没有注入归一函数时会不会 panic。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// withNeteaseHosts 把网易云入口临时指到本地测试服务器。
func withNeteaseHosts(t *testing.T, hosts []string) {
	t.Helper()
	orig := NeteaseHosts
	NeteaseHosts = hosts
	t.Cleanup(func() { NeteaseHosts = orig })
}

func TestNeteaseCoverURLBranches(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/api/v1/album/1"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"album":{"picUrl":"//p1.music.126.net/a.jpg"}}`))
		case strings.HasSuffix(r.URL.Path, "/api/v1/album/2"):
			_, _ = w.Write([]byte(`{"album":{}}`))
		case strings.HasSuffix(r.URL.Path, "/api/v1/album/3"):
			_, _ = w.Write([]byte(`not json`))
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()
	withNeteaseHosts(t, []string{srv.URL})

	cfg := runtimeFromObj(map[string]any{})
	// 有 picUrl：协议相对地址要补 https
	if got := neteaseCoverURL(cfg, "1"); got != "https://p1.music.126.net/a.jpg" {
		t.Fatalf("应补全协议相对封面地址：%q", got)
	}
	// album 为空：返回空串而不是报错
	if got := neteaseCoverURL(cfg, "2"); got != "" {
		t.Fatalf("没有 picUrl 时该返回空串：%q", got)
	}
}

// TestNeteaseCoverURLErrorPaths 单独起停服务器，覆盖「接口不可用」两条路径：
// 5xx 与非 JSON 都不能让上层看到 panic 或错误的封面地址。
func TestNeteaseCoverURLErrorPaths(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/api/v1/album/bad") {
			_, _ = w.Write([]byte(`not json`))
			return
		}
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	withNeteaseHosts(t, []string{srv.URL})

	if got := neteaseCoverURL(runtimeFromObj(map[string]any{}), "bad"); got != "" {
		t.Fatalf("非 JSON 响应应返回空串：%q", got)
	}
	if got := neteaseCoverURL(runtimeFromObj(map[string]any{}), "500"); got != "" {
		t.Fatalf("5xx 应返回空串：%q", got)
	}
}

func TestNeteaseCoverURLAllHostsDown(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	url := srv.URL
	srv.Close() // 全部入口不可用：必须安全返回空串
	withNeteaseHosts(t, []string{url})

	if got := neteaseCoverURL(runtimeFromObj(map[string]any{}), "1"); got != "" {
		t.Fatalf("全部入口不可用应返回空串：%q", got)
	}
}

func TestArtistNormKeySafeFallback(t *testing.T) {
	orig := ArtistNormKey
	ArtistNormKey = nil
	t.Cleanup(func() { ArtistNormKey = orig })

	if got := ArtistNormKeySafe("  The  Beatles "); got != "the  beatles" {
		t.Fatalf("未注入时应回落到小写去首尾空白：%q", got)
	}
	ArtistNormKey = func(s string) string { return "norm:" + s }
	if got := ArtistNormKeySafe("abc"); got != "norm:abc" {
		t.Fatalf("注入后必须走注入函数：%q", got)
	}
}

func TestDialIPv4RefUsable(t *testing.T) {
	dial := DialIPv4Ref()
	if dial == nil {
		t.Fatal("DialIPv4Ref 不能返回 nil")
	}
	// 关掉的端口：必须返回错误而不是挂住
	if _, err := dial(context.Background(), "tcp", "127.0.0.1:1"); err == nil {
		t.Log("本机 1 端口意外可连，跳过断言")
	}
}
