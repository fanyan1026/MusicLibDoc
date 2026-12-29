package provider

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func diagTextForTest(cfg *Runtime) string {
	var parts []string
	for _, e := range cfg.DiagList() {
		if s, ok := e.(string); ok {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "\n")
}

func newDiagCfg() *Runtime { return runtimeFromObj(map[string]any{}).WithDiag() }

// QQ 各入口在传输失败、坏 JSON、空曲目等路径上都必须留下诊断；
// 正常成功、合法空结果以及「老接口失败但 musicu 兜底成功」不应误报。
func TestQqProviderDiagFailurePaths(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/smartbox_new.fcg"):
			switch r.URL.Query().Get("key") {
			case "bad", "albumbad":
				_, _ = w.Write([]byte(`nope`))
			case "err":
				w.WriteHeader(http.StatusBadGateway)
			case "empty":
				_, _ = w.Write([]byte(`{"data":{"song":{"itemlist":[]}}}`))
			default:
				_, _ = w.Write([]byte(`{"data":{"song":{"itemlist":[{"mid":"m1","id":"1","name":"歌","singer":"歌手"}]}}}`))
			}
		case strings.HasSuffix(r.URL.Path, "/soso/fcgi-bin/client_search_cp"):
			_, _ = w.Write([]byte(`nope`))
		case strings.HasSuffix(r.URL.Path, "/fcg_play_single_song.fcg"):
			switch r.URL.Query().Get("songmid") {
			case "badsong":
				_, _ = w.Write([]byte(`nope`))
			case "emptysong":
				_, _ = w.Write([]byte(`{"data":{}}`))
			case "errsong":
				w.WriteHeader(http.StatusBadGateway)
			default:
				_, _ = w.Write([]byte(`{"data":[{"album":{"mid":"am","name":"专辑"},"singer":[{"name":"歌手","mid":"sm"}]}]}`))
			}
		case strings.HasSuffix(r.URL.Path, "/fcg_v8_album_info_cp.fcg"):
			if r.URL.Query().Get("albummid") == "codebad" {
				_, _ = w.Write([]byte(`{"data":{}}`))
				return
			}
			_, _ = w.Write([]byte(`nope`))
		case strings.HasSuffix(r.URL.Path, "/musicu.fcg"):
			raw, _ := io.ReadAll(r.Body)
			body := string(raw)
			if strings.Contains(body, "GetAlbumDetail") {
				switch {
				case strings.Contains(body, "fallback"):
					_, _ = w.Write([]byte(`{"req_0":{"code":0,"data":{"basicInfo":{"albumName":"兜底专辑","publishDate":"2020"},"songList":[{"name":"歌","mid":"s1","interval":100}]}}}`))
				case strings.Contains(body, "codebad"):
					_, _ = w.Write([]byte(`{"req_0":{"code":123,"data":{}}}`))
				default:
					_, _ = w.Write([]byte(`nope`))
				}
				return
			}
			switch {
			case strings.Contains(body, "smbadjson"):
				_, _ = w.Write([]byte(`nope`))
			case strings.Contains(body, "smhttp"):
				w.WriteHeader(http.StatusBadGateway)
			default:
				_, _ = w.Write([]byte(`{"req_0":{"code":0,"data":{"albumList":[],"total":0}}}`))
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	withQQAlbumEndpoints(t, srv.URL)
	withQQEndpoints(t, srv.URL)

	// smartbox：坏 JSON/网络失败留诊断，合法空结果不误报。
	cfg := newDiagCfg()
	if got := QqSmartboxItems(cfg, "bad", 3); got != nil {
		t.Fatalf("坏 JSON 应返回 nil：%+v", got)
	}
	if txt := diagTextForTest(cfg); !strings.Contains(txt, "JSON") {
		t.Fatalf("smartbox 坏 JSON 应记录解析诊断：%q", txt)
	}
	cfg = newDiagCfg()
	if got := QqSmartboxItems(cfg, "err", 3); got != nil {
		t.Fatalf("网络失败应返回 nil：%+v", got)
	}
	if diagTextForTest(cfg) == "" {
		t.Fatal("smartbox 网络失败应记录诊断")
	}
	cfg = newDiagCfg()
	if got := QqSmartboxItems(cfg, "empty", 3); got != nil {
		t.Fatalf("合法空结果应返回 nil：%+v", got)
	}
	if diagTextForTest(cfg) != "" {
		t.Fatalf("合法空结果不应记录诊断：%q", diagTextForTest(cfg))
	}

	// 备用搜索：坏 JSON。
	cfg = newDiagCfg()
	if got := qqLegacySearch(cfg, model.Track{Title: "歌"}, 3); got != nil {
		t.Fatalf("备用搜索坏 JSON 应返回 nil：%+v", got)
	}
	if txt := diagTextForTest(cfg); !strings.Contains(txt, "JSON") {
		t.Fatalf("备用搜索坏 JSON 应记录解析诊断：%q", txt)
	}

	// 单曲详情：坏 JSON、空曲目、网络失败；正常响应不误报。
	cfg = newDiagCfg()
	if got := QqSongDetail(cfg, "badsong"); got != nil {
		t.Fatalf("坏 JSON 应返回 nil：%+v", got)
	}
	if txt := diagTextForTest(cfg); !strings.Contains(txt, "JSON") {
		t.Fatalf("单曲详情坏 JSON 应记录解析诊断：%q", txt)
	}
	cfg = newDiagCfg()
	if got := QqSongDetail(cfg, "emptysong"); got != nil {
		t.Fatalf("空曲目应返回 nil：%+v", got)
	}
	if txt := diagTextForTest(cfg); !strings.Contains(txt, "未返回曲目") {
		t.Fatalf("单曲详情空曲目应记录诊断：%q", txt)
	}
	cfg = newDiagCfg()
	if got := QqSongDetail(cfg, "errsong"); got != nil {
		t.Fatalf("网络失败应返回 nil：%+v", got)
	}
	if diagTextForTest(cfg) == "" {
		t.Fatal("单曲详情网络失败应记录诊断")
	}
	cfg = newDiagCfg()
	if got := QqSongDetail(cfg, "good"); got == nil {
		t.Fatal("正常单曲详情应返回结果")
	}
	if diagTextForTest(cfg) != "" {
		t.Fatalf("正常单曲详情不应记录诊断：%q", diagTextForTest(cfg))
	}

	// 专辑详情：老接口失败但 musicu 兜底成功 → 不误报；两条都失败才记录原因。
	cfg = newDiagCfg()
	if d := QqAlbumDetail(cfg, "fallback"); d == nil || d.Name != "兜底专辑" {
		t.Fatalf("musicu 兜底应成功：%+v", d)
	}
	if diagTextForTest(cfg) != "" {
		t.Fatalf("兜底成功不应把老接口失败记成诊断：%q", diagTextForTest(cfg))
	}
	cfg = newDiagCfg()
	if d := QqAlbumDetail(cfg, "bothbad"); d != nil {
		t.Fatalf("两条路径都坏时应返回 nil：%+v", d)
	}
	if txt := diagTextForTest(cfg); !strings.Contains(txt, "旧接口") || !strings.Contains(txt, "musicu") || !strings.Contains(txt, "JSON") {
		t.Fatalf("两条路径都失败应记录两边具体原因：%q", txt)
	}
	cfg = newDiagCfg()
	if d := QqAlbumDetail(cfg, "codebad"); d != nil {
		t.Fatalf("musicu 业务错误应返回 nil：%+v", d)
	}
	if txt := diagTextForTest(cfg); !strings.Contains(txt, "code=123") {
		t.Fatalf("musicu 业务错误应保留 code 原因：%q", txt)
	}

	// 专辑列表：坏 JSON、网络失败留诊断；合法空列表不误报。
	cfg = newDiagCfg()
	if _, _, err := qqAlbumListPage(cfg, "smbadjson", 0, 100); err == nil {
		t.Fatal("专辑列表坏 JSON 应返回错误")
	}
	if txt := diagTextForTest(cfg); !strings.Contains(txt, "JSON") {
		t.Fatalf("专辑列表坏 JSON 应记录解析诊断：%q", txt)
	}
	cfg = newDiagCfg()
	if _, _, err := qqAlbumListPage(cfg, "smhttp", 0, 100); err == nil {
		t.Fatal("专辑列表网络失败应返回错误")
	}
	if diagTextForTest(cfg) == "" {
		t.Fatal("专辑列表网络失败应记录诊断")
	}
	cfg = newDiagCfg()
	rows, total, err := qqAlbumListPage(cfg, "smempty", 0, 100)
	if err != nil || len(rows) != 0 || total != 0 {
		t.Fatalf("合法空列表应正常返回空：rows=%v total=%d err=%v", rows, total, err)
	}
	if diagTextForTest(cfg) != "" {
		t.Fatalf("合法空列表不应记录诊断：%q", diagTextForTest(cfg))
	}

	// smartbox 专辑列表：坏 JSON/网络失败留诊断；合法空结果不误报。
	cfg = newDiagCfg()
	if got := qqSmartboxAlbums(cfg, "albumbad", 8, map[string]bool{}); got != nil {
		t.Fatalf("坏 JSON 应返回 nil：%+v", got)
	}
	if txt := diagTextForTest(cfg); !strings.Contains(txt, "JSON") {
		t.Fatalf("专辑搜索坏 JSON 应记录解析诊断：%q", txt)
	}
	cfg = newDiagCfg()
	if got := qqSmartboxAlbums(cfg, "err", 8, map[string]bool{}); got != nil {
		t.Fatalf("网络失败应返回 nil：%+v", got)
	}
	if diagTextForTest(cfg) == "" {
		t.Fatal("专辑搜索网络失败应记录诊断")
	}
	cfg = newDiagCfg()
	if got := qqSmartboxAlbums(cfg, "empty", 8, map[string]bool{}); got != nil {
		t.Fatalf("合法空结果应返回 nil：%+v", got)
	}
	if diagTextForTest(cfg) != "" {
		t.Fatalf("合法空结果不应记录诊断：%q", diagTextForTest(cfg))
	}
}
