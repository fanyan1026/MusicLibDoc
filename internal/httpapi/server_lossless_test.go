package httpapi

// 频谱接口的缓存与返回整形，以及路由接线。真正的解码需要 ffmpeg，
// 端到端验证放在 internal/lossless/probe_test.go；这里只覆盖
// 「键怎么失效、字段怎么拼、路由有没有挂上」。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// ?seg 的解析：不传或非法值都落到 99（中间段），由现算逻辑夹取。
func TestSpectrumSegParse(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/api/track/spectrum?track=x", nil)
	if got := spectrumSeg(req); got != 99 {
		t.Fatalf("不传 seg 应为 99，实际 %d", got)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/track/spectrum?track=x&seg=2", nil)
	if got := spectrumSeg(req); got != 2 {
		t.Fatalf("seg=2 应原样返回，实际 %d", got)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/track/spectrum?track=x&seg=-3", nil)
	if got := spectrumSeg(req); got != 99 {
		t.Fatalf("负数 seg 应回落到 99，实际 %d", got)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/track/spectrum?track=x&seg=abc", nil)
	if got := spectrumSeg(req); got != 99 {
		t.Fatalf("非数字 seg 应回落到 99，实际 %d", got)
	}
}

// adminReq 构造一个通过网关鉴权的管理员请求，用法与 audit23_test 一致。
func adminReq(method, target string, body string) *http.Request {
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, target, nil)
	} else {
		req = httptest.NewRequest(method, target, strings.NewReader(body))
	}
	req.Header.Set("X-Trim-Userid", "1000")
	req.Header.Set("X-Trim-Isadmin", "1")
	return req.WithContext(context.WithValue(req.Context(), gatewayCtxKey{}, true))
}

func TestLosslessStartRejectsGet(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, adminReq(http.MethodGet, "/api/lossless", ""))
	if rec.Code != 405 {
		t.Fatalf("GET 应 405，实际 %d：%s", rec.Code, rec.Body.String())
	}
}

// 频谱接口会调用 ffmpeg/ffprobe 做全曲 FFT，只读访客不应有触发权限。
func TestSpectrumRejectsGatewayViewer(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	for _, p := range []string{"/api/track/spectrum?track=x", "/api/track/fullspectrum?track=x"} {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		req.Header.Set("X-Trim-Userid", "1001")
		req = req.WithContext(context.WithValue(req.Context(), gatewayCtxKey{}, true))
		rec := httptest.NewRecorder()
		Handler(fstest.MapFS{}).ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("GET %s 只读访客应 403，实际 %d：%s", p, rec.Code, rec.Body.String())
		}
		if code := decodeErrCode(t, rec); code != "viewer_forbidden" {
			t.Fatalf("GET %s 错误码应为 viewer_forbidden，实际 %q", p, code)
		}
	}
}

func TestTrackSpectrumUnknownTrackIs404(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, adminReq(http.MethodGet, "/api/track/spectrum?track=nope", ""))
	if rec.Code != 404 {
		t.Fatalf("不存在的曲目应 404，实际 %d：%s", rec.Code, rec.Body.String())
	}
}
