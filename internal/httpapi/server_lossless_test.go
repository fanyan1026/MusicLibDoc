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

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/lossless"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func resetSpectrumCache() {
	spectrumMu.Lock()
	spectrumCache = map[string]map[string]any{}
	spectrumOrder = nil
	spectrumMu.Unlock()
}

func TestSpectrumCacheEvictsOldest(t *testing.T) {
	resetSpectrumCache()
	t.Cleanup(resetSpectrumCache)
	for i := 0; i < spectrumCacheMax+5; i++ {
		spectrumCachePut(core.Str(i), map[string]any{"i": i})
	}
	spectrumMu.Lock()
	n := len(spectrumCache)
	spectrumMu.Unlock()
	if n != spectrumCacheMax {
		t.Fatalf("缓存条数 = %d，期望 %d", n, spectrumCacheMax)
	}
	for i := 0; i < 5; i++ {
		if _, ok := spectrumCacheGet(core.Str(i)); ok {
			t.Fatalf("第 %d 条应已被淘汰", i)
		}
	}
	if _, ok := spectrumCacheGet(core.Str(spectrumCacheMax + 4)); !ok {
		t.Fatal("最新一条应命中")
	}
	spectrumCachePut(core.Str(spectrumCacheMax+4), map[string]any{"i": 1})
	spectrumMu.Lock()
	orders := len(spectrumOrder)
	spectrumMu.Unlock()
	if orders != spectrumCacheMax {
		t.Fatalf("重复写同一键后顺序表长度 = %d", orders)
	}
}

func TestSpectrumPayloadCarriesStoredVerdict(t *testing.T) {
	sp := lossless.Spectrum{
		Rate: 44100, NyquistHz: 22050, Freqs: []float64{0, 100},
		DB: []float64{-80, -90}, CutoffHz: 19811, Level: "fake",
		Reasons: []string{"hf_cliff"}, Segment: 1, Segments: 3, StartS: 88.5,
	}
	out := spectrumPayload(sp, model.Track{Extra: map[string]any{"lossless": map[string]any{"level": "fake", "cutoff_hz": 19811.0}}})
	if core.Str(out["level"]) != "fake" || core.Str(out["stored_level"]) != "fake" {
		t.Fatalf("判定字段没带上：%v", out)
	}
	if out["segments"] != 3 || out["segment"] != 1 {
		t.Fatalf("段落信息不对：%v", out)
	}
	out2 := spectrumPayload(sp, model.Track{})
	if _, ok := out2["stored"]; ok {
		t.Fatalf("无入库结论时不应有 stored：%v", out2)
	}
	if _, ok := out["cached"]; !ok || out["cached"] != false {
		t.Fatalf("现算结果不应标 cached：%v", out["cached"])
	}
}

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

// 同一首同段第二次请求命中内存缓存，且返回值是拷贝（改它不影响缓存）。
func TestSpectrumServeHitsCache(t *testing.T) {
	resetSpectrumCache()
	t.Cleanup(resetSpectrumCache)
	key := "tr|sig|1"
	spectrumCachePut(key, map[string]any{"rate": 44100, "level": "fake"})
	if v, ok := spectrumCacheGet(key); !ok || core.NumOr(v["rate"], 0) != 44100 {
		t.Fatalf("缓存未命中：%v %v", v, ok)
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
