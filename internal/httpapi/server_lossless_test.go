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
	"github.com/fanyan1026/MusicLibDoc/internal/spectra"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func resetSpectrumCache() {
	spectrumMu.Lock()
	spectrumCache = map[string]core.Obj{}
	spectrumOrder = nil
	spectrumMu.Unlock()
}

func TestSpectrumCacheEvictsOldest(t *testing.T) {
	resetSpectrumCache()
	t.Cleanup(resetSpectrumCache)
	for i := 0; i < spectrumCacheMax+5; i++ {
		spectrumCachePut(core.Str(i), core.Obj{"i": i})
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
	spectrumCachePut(core.Str(spectrumCacheMax+4), core.Obj{"i": 1})
	spectrumMu.Lock()
	orders := len(spectrumOrder)
	spectrumMu.Unlock()
	if orders != spectrumCacheMax {
		t.Fatalf("重复写同一键后顺序表长度 = %d", orders)
	}
}

func TestSpectrumPayloadCarriesStoredVerdict(t *testing.T) {
	out := rowPayload(spectra.Row{
		Rate: 44100, NyquistHz: 22050, Freqs: []float64{0, 100},
		DB: []float64{-80, -90}, CutoffHz: 19811, Level: "fake",
		Reasons: []string{"hf_cliff"}, Segment: 1, Segments: 3, StartS: 88.5,
	}, core.Obj{"lossless": core.Obj{"level": "fake", "cutoff_hz": 19811.0}})
	if core.Str(out["level"]) != "fake" || core.Str(out["stored_level"]) != "fake" {
		t.Fatalf("判定字段没带上：%v", out)
	}
	if out["segments"] != 3 || out["segment"] != 1 {
		t.Fatalf("段落信息不对：%v", out)
	}
	out2 := rowPayload(spectra.Row{
		Rate: 44100, NyquistHz: 22050, Freqs: []float64{0, 100},
		DB: []float64{-80, -90}, Level: "ok", Segment: 1, Segments: 3,
	}, core.Obj{})
	if _, ok := out2["stored"]; ok {
		t.Fatalf("无入库结论时不应有 stored：%v", out2)
	}
}

// 谱面写盘后即使内存缓存被清空（相当于重启），也能从 spectra.sqlite 取回，
// 且默认请求（seg 不传）要挑出中间段。
func TestSpectrumDiskLayerServesMiddleSegment(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetSpectrumCache()
	t.Cleanup(func() {
		resetSpectrumCache()
		spectrumDBMu.Lock()
		if spectrumDB != nil {
			_ = spectrumDB.Close()
			spectrumDB, spectrumDBDir = nil, ""
		}
		spectrumDBMu.Unlock()
	})
	st := spectrumStore()
	if st == nil {
		t.Fatal("谱面库没初始化")
	}
	for seg := 0; seg < 3; seg++ {
		if err := st.Put("tr1", "900-1", spectra.Row{
			Rate: 48000, NyquistHz: 24000,
			CutoffHz: 19811, Level: "fake", Reasons: []string{"hf_cliff"},
			Segment: seg, Segments: 3, StartS: float64(seg) * 84.5,
			DB: []float64{-20, -40, -60},
		}); err != nil {
			t.Fatalf("写盘失败：%v", err)
		}
	}
	row, ok := spectrumFromDisk("tr1", "900-1", 99)
	if !ok {
		t.Fatal("盘上应有谱面")
	}
	if row.Segment != 1 {
		t.Fatalf("默认请求应给中间段 1，实际 %d", row.Segment)
	}
	out := rowPayload(row, core.Obj{})
	if core.NumOr(out["segments"], 0) != 3 {
		t.Fatalf("段数没带上：%v", out["segments"])
	}
	if out["cached"] != false {
		t.Fatalf("rowPayload 自身不该标 cached：%v", out["cached"])
	}
	if _, ok := spectrumFromDisk("tr1", "900-2", 99); ok {
		t.Fatal("签名不匹配时不该命中盘上缓存")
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

func TestTrackSpectrumUnknownTrackIs404(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, adminReq(http.MethodGet, "/api/track/spectrum?track=nope", ""))
	if rec.Code != 404 {
		t.Fatalf("不存在的曲目应 404，实际 %d：%s", rec.Code, rec.Body.String())
	}
}
