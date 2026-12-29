package httpapi

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
)

func TestProfileRoutesDisabledByDefault(t *testing.T) {
	t.Setenv(envkeys.MusicLibPprof, "")
	h := Handler(fstest.MapFS{})
	req := httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), "goroutine") {
		t.Fatalf("未开启 MUSICLIB_PPROF 时不应注册 pprof 路由：code=%d", rec.Code)
	}
}

func TestProfileRoutesRequireAdminOrLoopback(t *testing.T) {
	t.Setenv(envkeys.MusicLibPprof, "1")
	h := Handler(fstest.MapFS{})

	remote := httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil)
	remote.RemoteAddr = "192.0.2.10:12345"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, remote)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "pprof_forbidden") {
		t.Fatalf("非回环匿名请求应被拒绝：code=%d body=%s", rec.Code, rec.Body.String())
	}

	loopback := httptest.NewRequest(http.MethodGet, "/debug/pprof/", nil)
	loopback.RemoteAddr = "127.0.0.1:12345"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, loopback)
	if rec.Code != http.StatusOK {
		body, _ := io.ReadAll(rec.Body)
		t.Fatalf("回环请求应可访问 pprof：code=%d body=%s", rec.Code, body)
	}
	if !strings.Contains(rec.Body.String(), "goroutine") {
		t.Fatalf("pprof 首页内容异常：%s", rec.Body.String())
	}

	metricsReq := httptest.NewRequest(http.MethodGet, "/debug/metrics", nil)
	metricsReq.RemoteAddr = "192.0.2.10:12345"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, metricsReq)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "pprof_forbidden") {
		t.Fatalf("非回环访问指标应被拒绝：code=%d body=%s", rec.Code, rec.Body.String())
	}
	loopbackMetrics := httptest.NewRequest(http.MethodGet, "/debug/metrics", nil)
	loopbackMetrics.RemoteAddr = "127.0.0.1:12345"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, loopbackMetrics)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"playback"`) ||
		!strings.Contains(rec.Body.String(), `"scan"`) || !strings.Contains(rec.Body.String(), `"watch"`) ||
		!strings.Contains(rec.Body.String(), `"sqlite"`) ||
		!strings.Contains(rec.Body.String(), `"json_cache"`) || !strings.Contains(rec.Body.String(), `"static_cache"`) {
		t.Fatalf("指标响应异常：code=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestProfileMetricsDisabledByDefault(t *testing.T) {
	t.Setenv(envkeys.MusicLibPprof, "")
	h := Handler(fstest.MapFS{})
	req := httptest.NewRequest(http.MethodGet, "/debug/metrics", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"playback"`) {
		t.Fatalf("未开启 MUSICLIB_PPROF 时不应注册指标路由：code=%d body=%s", rec.Code, rec.Body.String())
	}
}
