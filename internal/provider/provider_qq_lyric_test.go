package provider

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func withQQLyricEndpoints(t *testing.T, base string) {
	t.Helper()
	oldMusicu, oldLegacy := QQMusicu, qqLegacyLyr
	QQMusicu = base + "/cgi-bin/musicu.fcg"
	qqLegacyLyr = base + "/lyric/fcgi-bin/fcg_query_lyric_new.fcg"
	t.Cleanup(func() { QQMusicu, qqLegacyLyr = oldMusicu, oldLegacy })
}

// 业务 code 非 0 必须当失败处理并回退旧接口，不能把空歌词当「平台无歌词」。
func TestQQMusicuCodeFallbackToLegacy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "musicu") {
			_, _ = w.Write([]byte(`{"req_0":{"code":123,"data":{"lyric":"","trans":""}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"lyric":"[00:01.00]旧接口歌词"}`))
	}))
	defer srv.Close()
	withQQLyricEndpoints(t, srv.URL)

	text, _, err := QqLyricTransEx(runtimeFromObj(map[string]any{"providers": map[string]any{"qq": true}}), "songmid1")
	if err != nil || !strings.Contains(text, "旧接口歌词") {
		t.Fatalf("musicu 业务码失败应回退旧接口：text=%q err=%v", text, err)
	}
}

// 新旧接口业务码都非 0 时必须返回错误，而不是静默返回空文本。
func TestQQMusicuAndLegacyCodesAreErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "musicu") {
			_, _ = w.Write([]byte(`{"code":500,"req_0":{"code":0,"data":{}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":501,"lyric":""}`))
	}))
	defer srv.Close()
	withQQLyricEndpoints(t, srv.URL)

	text, _, err := QqLyricTransEx(runtimeFromObj(map[string]any{"providers": map[string]any{"qq": true}}), "songmid2")
	if err == nil || text != "" {
		t.Fatalf("新旧接口都报业务错误时应返回错误：text=%q err=%v", text, err)
	}
}

// 成功响应（含 code=0）正常解析；旧接口缺 code 字段也按成功处理。
func TestQQMusicuSuccessAndLegacyMissingCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "musicu") {
			_ = json.NewEncoder(w).Encode(map[string]interface{}{
				"code": 0,
				"req_0": map[string]interface{}{
					"code": 0,
					"data": map[string]interface{}{"lyric": "[00:01.00]新接口歌词", "trans": ""},
				},
			})
			return
		}
		_, _ = io.WriteString(w, `{"lyric":"[00:01.00]旧接口歌词"}`)
	}))
	defer srv.Close()
	withQQLyricEndpoints(t, srv.URL)

	text, _, err := QqLyricTransEx(runtimeFromObj(map[string]any{"providers": map[string]any{"qq": true}}), "songmid3")
	if err != nil || !strings.Contains(text, "新接口歌词") {
		t.Fatalf("musicu 成功响应应正常返回：text=%q err=%v", text, err)
	}
}
