package provider

// Cookie 降级的路径测试：3xx/401/403 换空 Cookie 再试，429 与普通 4xx 不降级。
// 这些分支直接决定「Cookie 过期时任务还跑不跑得下去」，不能只靠真实站点验证。

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// withStats 把一份统计挂到 cfg 的 ctx 上，返回 cfg 与读取快照的函数。
func withStats(t *testing.T) (Obj, func() Obj) {
	t.Helper()
	cfg, done := WithCtx(Obj{}, WithRunStats(context.Background()))
	t.Cleanup(done)
	return cfg, func() Obj { return statsOf(ctxOf(cfg)).Snapshot() }
}

// cookieServer 造一个「只认空 Cookie」的服务：带 Cookie 先返回 bad，去掉后返回 200。
func cookieServer(t *testing.T, bad int) (*httptest.Server, *int32) {
	t.Helper()
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&hits, 1)
		if r.Header.Get("Cookie") != "" {
			if bad == http.StatusFound {
				w.Header().Set("Location", "https://example.com/login")
			}
			w.WriteHeader(bad)
			return
		}
		if n > 100 { // 防止意外循环
			t.Errorf("请求次数异常：%d", n)
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &hits
}

func TestHttpGetFallsBackToAnonymous(t *testing.T) {
	for _, bad := range []int{http.StatusFound, http.StatusUnauthorized, http.StatusForbidden} {
		srv, _ := cookieServer(t, bad)
		cfg, snap := withStats(t)
		body, err := HttpGetCtx(ctxOf(cfg), cfg, srv.URL, nil, "MUSIC_U=expired")
		if err != nil {
			t.Fatalf("状态码 %d 时降级失败：%v", bad, err)
		}
		if string(body) != `{"ok":true}` {
			t.Fatalf("降级后正文 = %q", body)
		}
		s := snap()
		if s == nil || core.NumOr(s["no_cookie_used"], 0) != 1 {
			t.Fatalf("应记一次空 Cookie 重试成功，快照 = %v", s)
		}
	}
}

func TestHttpGetKeepsCookieErrWhenFallbackFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized) // 空 Cookie 也一样 401
	}))
	t.Cleanup(srv.Close)
	cfg, _ := withStats(t)
	_, err := HttpGetCtx(ctxOf(cfg), cfg, srv.URL, nil, "MUSIC_U=expired")
	var ae *authErr
	if !errors.As(err, &ae) || ae.status != http.StatusUnauthorized {
		t.Fatalf("应返回带 Cookie 的鉴权错误，实际 %v", err)
	}
}

func TestHttpGetNoCookieIfNotAuth(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusBadRequest) // 参数错，与 Cookie 无关
	}))
	t.Cleanup(srv.Close)
	cfg, snap := withStats(t)
	if _, err := HttpGetCtx(ctxOf(cfg), cfg, srv.URL, nil, "MUSIC_U=ok"); err == nil {
		t.Fatalf("400 应报错")
	}
	if got := atomic.LoadInt32(&hits); got != 1 {
		t.Fatalf("400 不该降级重试，实际请求 %d 次", got)
	}
	if s := snap(); s != nil && core.NumOr(s["no_cookie_used"], 0) != 0 {
		t.Fatalf("不该记空 Cookie 重试：%v", s)
	}
}

func TestHttpGetNoCookieFallbackOn429(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(srv.Close)
	cfg, snap := withStats(t)
	if _, err := HttpGetCtx(ctxOf(cfg), cfg, srv.URL, nil, "MUSIC_U=ok"); err == nil {
		t.Fatalf("429 应报错")
	}
	// 429 本身会重试一次（两次尝试），但不能再多出「空 Cookie」那一轮。
	if got := atomic.LoadInt32(&hits); got != 2 {
		t.Fatalf("429 应只有原有两次尝试，实际 %d 次", got)
	}
	if s := snap(); s == nil || core.NumOr(s["rate_limit"], 0) < 1 {
		t.Fatalf("应记一次 429，快照 = %v", s)
	}
}

func TestHttpGetNoCookieNoStatsWhenAnonymous(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	cfg, _ := withStats(t)
	if _, err := HttpGetCtx(ctxOf(cfg), cfg, srv.URL, nil, ""); err != nil {
		t.Fatalf("匿名请求应成功：%v", err)
	}
}
