package provider

// LRCLIB 检索此前 0%：它是「拿不到歌词」时最常用的兜底源，解析字段
// （syncedLyrics / plainLyrics / duration）一旦错位，候选就会带着空歌词进入打分。

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func withLRCLIBBase(t *testing.T, base string) {
	t.Helper()
	orig := LRCLIBAPIBase
	LRCLIBAPIBase = base
	t.Cleanup(func() { LRCLIBAPIBase = orig })
}

func TestSearchLRCLIBPrefersSyncedGet(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/get":
			_, _ = w.Write([]byte(`{"id":7,"trackName":"歌","artistName":"某人","albumName":"专辑",
				"duration":198,"syncedLyrics":"[00:01.00]第一句","plainLyrics":"第一句"}`))
		case r.URL.Path == "/api/search":
			_, _ = w.Write([]byte(`[]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	withLRCLIBBase(t, srv.URL+"/api/")

	got := searchLRCLIB(runtimeFromObj(map[string]any{}), model.Track{Title: "歌", Artist: "某人", Album: "专辑", Duration: 198}, 5)
	if len(got) != 1 {
		t.Fatalf("get 命中同步歌词时应直接返回一条：%+v", got)
	}
	if got[0].Source != "LRCLIB" || got[0].Text == "" || !got[0].HasSync {
		t.Fatalf("候选字段映射错误：%+v", got[0])
	}
}

func TestSearchLRCLIBSendsAppID(t *testing.T) {
	var gotID string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotID = r.Header.Get("App-Id")
		_, _ = w.Write([]byte(`{"id":1,"trackName":"歌","artistName":"某人","syncedLyrics":"[00:01.00]第一句"}`))
	}))
	defer srv.Close()
	withLRCLIBBase(t, srv.URL+"/api/")

	searchLRCLIB(runtimeFromObj(map[string]any{"lrclib": map[string]any{"app_id": "自定义App"}}), model.Track{Title: "歌", Artist: "某人"}, 5)
	if gotID != "自定义App" {
		t.Fatalf("LRCLIB 请求应带配置里的 App-Id，实际 %q", gotID)
	}

	gotID = ""
	searchLRCLIB(runtimeFromObj(map[string]any{}), model.Track{Title: "歌", Artist: "某人"}, 5)
	if gotID != "MusicLibDoc" {
		t.Fatalf("LRCLIB App-Id 留空时应回落到内置默认值，实际 %q", gotID)
	}
}

func TestSearchLRCLIBFallsBackToSearch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/get":
			// 只有纯文本歌词：get 不算命中，必须继续走 search
			_, _ = w.Write([]byte(`{"id":1,"trackName":"歌","plainLyrics":"第一句"}`))
		case "/api/search":
			_, _ = w.Write([]byte(`[
				{"id":1,"trackName":"歌","artistName":"某人","duration":198,"syncedLyrics":"[00:01.00]第一句"},
				{"id":2,"trackName":"歌","artistName":"某人","duration":200,"plainLyrics":"纯文本"}]`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	withLRCLIBBase(t, srv.URL+"/api/")

	got := searchLRCLIB(runtimeFromObj(map[string]any{}), model.Track{Title: "歌", Artist: "某人"}, 1)
	if len(got) != 1 {
		t.Fatalf("search 结果应按 limit 截断：%+v", got)
	}
	if got[0].ID != "1" {
		t.Fatalf("首条应是最相关的 get 结果：%+v", got[0])
	}
}

func TestSearchLRCLIBFailures(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	withLRCLIBBase(t, srv.URL+"/api/")

	if got := searchLRCLIB(runtimeFromObj(map[string]any{}), model.Track{Title: "歌"}, 5); got != nil {
		t.Fatalf("接口失败应返回 nil：%+v", got)
	}
}

func TestSearchLRCLIBSearchReturnsNilOnBadJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/search" {
			_, _ = w.Write([]byte(`nope`))
			return
		}
		_, _ = w.Write([]byte(`{"id":1}`))
	}))
	defer srv.Close()
	withLRCLIBBase(t, srv.URL+"/api/")

	if got := searchLRCLIB(runtimeFromObj(map[string]any{}), model.Track{Title: "歌"}, 5); got != nil {
		t.Fatalf("search 非 JSON 应返回 nil：%+v", got)
	}
}
