package provider

// QQ 音乐这条链路此前 0%：smartbox / 老搜索 / 专辑封面 / JSON POST 四个入口
// 只靠「常量 URL」挡住，没法在单测里验证解析分支。这里把入口改成包内变量
// （与 NeteaseHosts 一致）后指到本地测试服务器，不联网也能覆盖真实解析逻辑。

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// withQQEndpoints 把 QQ 入口临时指到本地测试服务器。
func withQQEndpoints(t *testing.T, base string) {
	t.Helper()
	origSmartbox, origSoso, origSingle := QQSmartbox, qqLegacySoso, QQSingleSong
	QQSmartbox = base + "/splcloud/fcgi-bin/smartbox_new.fcg"
	qqLegacySoso = base + "/soso/fcgi-bin/client_search_cp"
	QQSingleSong = base + "/v8/fcg-bin/fcg_play_single_song.fcg"
	t.Cleanup(func() {
		QQSmartbox, qqLegacySoso, QQSingleSong = origSmartbox, origSoso, origSingle
	})
}

func TestQqSmartboxItemsParsesItemlist(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/splcloud/fcgi-bin/smartbox_new.fcg") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"data":{"song":{"itemlist":[
			{"mid":"000aaa","id":"100","name":"第一首","singer":"某人"},
			{"mid":"000bbb","id":"101","name":"第二首","singer":"另一人"}
		]}}}`))
	}))
	defer srv.Close()
	withQQEndpoints(t, srv.URL)

	got := QqSmartboxItems(runtimeFromObj(map[string]any{}), "第一首", 8)
	if len(got) != 2 {
		t.Fatalf("应解析出两条候选：%+v", got)
	}
	if got[0].Source != "QQ音乐" || got[0].ID != "000aaa" || got[0].Title != "第一首" {
		t.Fatalf("候选字段映射错误：%+v", got[0])
	}
	if !got[0].HasSync {
		t.Fatal("QQ 候选应标记为可带同步歌词")
	}
	// limit 截断
	if got := QqSmartboxItems(runtimeFromObj(map[string]any{}), "第一首", 1); len(got) != 1 {
		t.Fatalf("limit 应截断结果：%+v", got)
	}
}

func TestQqSmartboxItemsRejectsEmptyAndBroken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("key") == "bad" {
			_, _ = w.Write([]byte(`nope`))
			return
		}
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	withQQEndpoints(t, srv.URL)

	if got := QqSmartboxItems(runtimeFromObj(map[string]any{}), "  ", 5); got != nil {
		t.Fatalf("空关键词不该发请求：%+v", got)
	}
	if got := QqSmartboxItems(runtimeFromObj(map[string]any{}), "bad", 5); got != nil {
		t.Fatalf("非 JSON 响应应返回 nil：%+v", got)
	}
	if got := QqSmartboxItems(runtimeFromObj(map[string]any{}), "err", 5); got != nil {
		t.Fatalf("接口失败应返回 nil：%+v", got)
	}
}

func TestQqLegacySearchParsesList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/soso/fcgi-bin/client_search_cp") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"data":{"song":{"list":[
			{"songmid":"mid1","songid":"111","songname":"歌一","albumname":"专辑一","interval":180,
			 "singer":[{"name":"甲"},{"name":"乙"}]},
			{"songmid":"","songid":"222","songname":"歌二","albumname":"","interval":200,"singer":[]}
		]}}}`))
	}))
	defer srv.Close()
	withQQEndpoints(t, srv.URL)

	got := qqLegacySearch(runtimeFromObj(map[string]any{}), model.Track{Title: "歌一", Artist: "甲"}, 10)
	if len(got) != 2 {
		t.Fatalf("应解析两条：%+v", got)
	}
	if got[0].ID != "mid1" || got[0].Artist != "甲/乙" || got[0].Duration != 180 {
		t.Fatalf("第一条字段映射错误：%+v", got[0])
	}
	// 没有 songmid 时用 songid 兜底，不能产出空 ID 的候选
	if got[1].ID != "222" {
		t.Fatalf("songmid 为空时应回落 songid：%+v", got[1])
	}
	if got[0].Source != "QQ音乐" {
		t.Fatalf("来源应为 QQ音乐：%+v", got[0])
	}
}

func TestQqLegacySearchFailureReturnsNil(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	withQQEndpoints(t, srv.URL)

	if got := qqLegacySearch(runtimeFromObj(map[string]any{}), model.Track{Title: "歌"}, 5); got != nil {
		t.Fatalf("接口失败应返回 nil：%+v", got)
	}
}

func TestQqCoverURLParsesData(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("albummid") {
		case "photo":
			_, _ = w.Write([]byte(`{"data":{"photo":"//p.y.qq.com/a.jpg"}}`))
		case "front":
			_, _ = w.Write([]byte(`{"data":{"front_pic":"//p.y.qq.com/b.jpg"}}`))
		case "empty":
			_, _ = w.Write([]byte(`{"data":{}}`))
		case "nodata":
			_, _ = w.Write([]byte(`{}`))
		default:
			_, _ = w.Write([]byte(`nope`))
		}
	}))
	defer srv.Close()
	// 专辑详情入口与 smartbox 同源：把它指到测试服务器即可覆盖封面解析分支。
	origAlbum := QQAlbumInfoURL
	QQAlbumInfoURL = srv.URL
	t.Cleanup(func() { QQAlbumInfoURL = origAlbum })

	cfg := runtimeFromObj(map[string]any{})
	if got := qqCoverURL(cfg, "photo"); got != "https://p.y.qq.com/a.jpg" {
		t.Fatalf("photo 应补 https：%q", got)
	}
	if got := qqCoverURL(cfg, "front"); got != "https://p.y.qq.com/b.jpg" {
		t.Fatalf("front_pic 字段未识别：%q", got)
	}
	if got := qqCoverURL(cfg, "empty"); got != "" {
		t.Fatalf("data 为空应返回空串：%q", got)
	}
	if got := qqCoverURL(cfg, "nodata"); got != "" {
		t.Fatalf("没有 data 应返回空串：%q", got)
	}
}

func TestPostJSONSendsBodyAndReadsResult(t *testing.T) {
	var gotBody string
	var gotCookie string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		gotCookie = r.Header.Get("Cookie")
		buf := make([]byte, r.ContentLength)
		_, _ = r.Body.Read(buf)
		gotBody = string(buf)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	out, err := PostJSON(runtimeFromObj(map[string]any{}), srv.URL, []byte(`{"q":"x"}`), map[string]string{"X-Test": "1"}, "key=v")
	if err != nil {
		t.Fatalf("正常 POST 不该失败：%v", err)
	}
	if !strings.Contains(string(out), `"ok":true`) {
		t.Fatalf("应返回响应体：%q", out)
	}
	if gotBody != `{"q":"x"}` {
		t.Fatalf("请求体应原样发出：%q", gotBody)
	}
	if gotCookie != "key=v" {
		t.Fatalf("Cookie 应透传：%q", gotCookie)
	}
}

func TestPostJSONErrorPaths(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer srv.Close()
	if _, err := PostJSON(runtimeFromObj(map[string]any{}), srv.URL, []byte(`{}`), nil, ""); err == nil {
		t.Fatal("5xx 必须报错")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := PostJSONCtx(ctx, runtimeFromObj(map[string]any{}), srv.URL, []byte(`{}`), nil, ""); err != context.Canceled {
		t.Fatalf("取消必须返回 context.Canceled，实际 %v", err)
	}
}

// smartbox 的曲目/专辑列表要先过滤空 id 与重复项，再按 limit 截断；
// 否则前几条无效时最终返回条数不足，后面的有效候选被截掉。
func TestQqSmartboxLimitCountsFilteredItems(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{
			"song":{"itemlist":[
				{"mid":"","name":"空id","singer":"甲"},
				{"mid":"dup","id":"1","name":"重复","singer":"乙"},
				{"mid":"dup","id":"1","name":"重复","singer":"乙"},
				{"mid":"ok1","id":"2","name":"有效一","singer":"丙"},
				{"mid":"ok2","id":"3","name":"有效二","singer":"丁"}
			]},
			"album":{"itemlist":[
				{"mid":"","id":"","name":"空专辑","singer":"甲"},
				{"mid":"adup","id":"10","name":"重复专辑","singer":"乙"},
				{"mid":"adup","id":"10","name":"重复专辑","singer":"乙"},
				{"mid":"aok1","id":"11","name":"有效专辑一","singer":"丙"},
				{"mid":"aok2","id":"12","name":"有效专辑二","singer":"丁"}
			]}
		}}`))
	}))
	defer srv.Close()
	withQQEndpoints(t, srv.URL)

	items := QqSmartboxItems(runtimeFromObj(map[string]any{}), "某歌", 2)
	if len(items) != 2 || items[0].ID != "dup" || items[1].ID != "ok1" {
		t.Fatalf("曲目列表应先过滤再截断，实际 %+v", items)
	}
	albums := qqSmartboxAlbums(runtimeFromObj(map[string]any{}), "某专辑", 2, map[string]bool{})
	if len(albums) != 2 || albums[0].ID != "adup" || albums[1].ID != "aok1" {
		t.Fatalf("专辑列表应先过滤再截断，实际 %+v", albums)
	}
}
