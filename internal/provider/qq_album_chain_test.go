package provider

// QQ 专辑级链路补测：专辑详情（老接口 + musicu 兜底）、单曲详情、按歌手抓专辑、
// 专辑检索。全部把入口指到 httptest 本地服务器，不联网。

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// withQQAlbumEndpoints 把专辑级入口（老接口、单曲、musicu、smartbox）一起指到本地服务器。
func withQQAlbumEndpoints(t *testing.T, base string) {
	t.Helper()
	origAlbum := QQAlbumInfoURL
	origSingle, origMusicu, origSmartbox := QQSingleSong, QQMusicu, QQSmartbox
	QQAlbumInfoURL = base + "/v8/fcg-bin/fcg_v8_album_info_cp.fcg"
	QQSingleSong = base + "/v8/fcg-bin/fcg_play_single_song.fcg"
	QQMusicu = base + "/cgi-bin/musicu.fcg"
	QQSmartbox = base + "/splcloud/fcgi-bin/smartbox_new.fcg"
	t.Cleanup(func() {
		QQAlbumInfoURL = origAlbum
		QQSingleSong, QQMusicu, QQSmartbox = origSingle, origMusicu, origSmartbox
	})
}

func TestParseQQAlbumInfoPrefersSongNameThenTitleThenName(t *testing.T) {
	body := []byte(`{"data":{"name":"四季","singername":"某人","aDate":"2021-05-06",
		"list":[
			{"songname":"第一首","songmid":"m1","interval":201,"belongCD":"1"},
			{"title":"第二首","songmid":"m2","interval":180.5,"belongCD":"2"},
			{"name":"第三首","songmid":"m3"},
			{"songname":"   "}
		]}}`)
	d := parseQQAlbumInfo(body)
	if d == nil {
		t.Fatal("应解析出专辑详情")
	}
	if d.Name != "四季" || d.Artist != "某人" || d.Year != 2021 {
		t.Fatalf("专辑字段不对：%+v", d)
	}
	if len(d.Songs) != 3 || d.Songs[0] != "第一首" || d.Songs[1] != "第二首" || d.Songs[2] != "第三首" {
		t.Fatalf("曲目名兜底顺序不对：%v", d.Songs)
	}
	if d.Size != 3 {
		t.Fatalf("没有 total 时曲目数应回落到实际条数：%d", d.Size)
	}
	if d.Discs != 2 {
		t.Fatalf("按 belongCD 去重应得 2 碟：%d", d.Discs)
	}
	if d.SongsMeta[1].Duration != 180.5 {
		t.Fatalf("时长没保留两位：%+v", d.SongsMeta[1])
	}
}

func TestParseQQAlbumInfoRejectsEmpty(t *testing.T) {
	for _, body := range []string{`nope`, `{}`, `{"data":{}}`, `{"data":{"list":[]}}`} {
		if d := parseQQAlbumInfo([]byte(body)); d != nil {
			t.Fatalf("%s 不该解析出详情：%+v", body, d)
		}
	}
}

func TestParseQQMusicuAlbumDetail(t *testing.T) {
	body := []byte(`{"req_0":{"data":{"basicInfo":{"albumName":"夜曲","publishDate":"2019-08-01"},
		"songList":[{"name":"A","mid":"a1","interval":100},{"name":"  "},{"name":"B","mid":"b1","interval":90.25}]}}}`)
	d := ParseQQMusicuAlbumDetail(body)
	if d == nil {
		t.Fatal("musicu 详情应解析成功")
	}
	if d.Name != "夜曲" || d.Year != 2019 || d.Size != 2 || len(d.Songs) != 2 || d.Discs != 1 {
		t.Fatalf("musicu 字段不对：%+v", d)
	}
	if d.SongsMeta[1].ID != "b1" || d.SongsMeta[1].Duration != 90.25 {
		t.Fatalf("曲目元信息不对：%+v", d.SongsMeta[1])
	}
	if d2 := ParseQQMusicuAlbumDetail([]byte(`bad`)); d2 != nil {
		t.Fatalf("坏 JSON 应返回 nil：%+v", d2)
	}
}

func TestQqAlbumDetailUsesLegacyThenFallsBackToMusicu(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/fcg_v8_album_info_cp.fcg"):
			if r.URL.Query().Get("albummid") == "legacy" {
				_, _ = w.Write([]byte(`{"data":{"name":"老接口专辑","list":[{"songname":"一"}]}}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":{}}`))
		case strings.HasSuffix(r.URL.Path, "/musicu.fcg"):
			_, _ = w.Write([]byte(`{"req_0":{"data":{"basicInfo":{"albumName":"musicu专辑"},"songList":[{"name":"二","mid":"x"}]}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	withQQAlbumEndpoints(t, srv.URL)

	if d := QqAlbumDetail(runtimeFromObj(map[string]any{}), "legacy"); d == nil || d.Name != "老接口专辑" {
		t.Fatalf("老接口能出结果时不该走兜底：%+v", d)
	}
	if d := QqAlbumDetail(runtimeFromObj(map[string]any{}), "fallback"); d == nil || d.Name != "musicu专辑" {
		t.Fatalf("老接口空结果时应退到 musicu：%+v", d)
	}
	if d := QqAlbumDetail(runtimeFromObj(map[string]any{}), ""); d != nil {
		t.Fatalf("空 albummid 应直接返回 nil：%+v", d)
	}
}

func TestQqSongDetailShapes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("songmid") {
		case "flat":
			_, _ = w.Write([]byte(`{"data":[{"album":{"mid":"am","name":"专辑"},"singer":[{"name":"歌手","mid":"sm"}],"interval":123}]}`))
		case "list":
			_, _ = w.Write([]byte(`{"data":{"list":[{"album":{"mid":"am2","name":"专辑2"},"singer":[{"name":"歌手2","mid":"sm2"}],"interval":"88"}]}}`))
		case "track":
			_, _ = w.Write([]byte(`{"data":{"track_list":[{"album":{"mid":"am3"},"singer":[]}]}}`))
		case "empty":
			_, _ = w.Write([]byte(`{"data":{}}`))
		default:
			w.Write([]byte(`bad`))
		}
	}))
	defer srv.Close()
	withQQAlbumEndpoints(t, srv.URL)

	got := QqSongDetail(runtimeFromObj(map[string]any{}), "flat")
	if got == nil || got["album_mid"] != "am" || got["singer_name"] != "歌手" || got["singer_mid"] != "sm" {
		t.Fatalf("data 数组形状解析不对：%+v", got)
	}
	// interval 是字符串时 NumOr 不认（QQ 正常返回数字，这里只锁 album 字段兜底）
	if got := QqSongDetail(runtimeFromObj(map[string]any{}), "list"); got == nil || got["album_mid"] != "am2" || got["singer_mid"] != "sm2" {
		t.Fatalf("data.list 形状解析不对：%+v", got)
	}
	if got := QqSongDetail(runtimeFromObj(map[string]any{}), "track"); got == nil || got["album_mid"] != "am3" || got["singer_mid"] != "" {
		t.Fatalf("track_list 形状解析不对：%+v", got)
	}
	if got := QqSongDetail(runtimeFromObj(map[string]any{}), "empty"); got != nil {
		t.Fatalf("空列表应返回 nil：%+v", got)
	}
	if got := QqSongDetail(runtimeFromObj(map[string]any{}), ""); got != nil {
		t.Fatalf("空 songmid 应返回 nil：%+v", got)
	}
}

func TestQqAlbumListBySingerPagesAndDedup(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/musicu.fcg") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		calls++
		if calls == 1 {
			_, _ = w.Write([]byte(`{"req_0":{"data":{"total":3,"albumList":[
				{"albumMid":"a1","albumName":"第一张","singerName":"歌手","totalNum":10,"publishDate":"2020"},
				{"mid":"a2","name":"第二张","publicTime":"2018-02"},
				{"albumMid":"a1","albumName":"重复"}
			]}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"req_0":{"data":{"total":3,"albumList":[{"albumMid":"a3","albumName":"第三张"}]}}}`))
	}))
	defer srv.Close()
	withQQAlbumEndpoints(t, srv.URL)

	items := QqAlbumListBySinger(runtimeFromObj(map[string]any{}), "sm", 8)
	if len(items) != 3 {
		t.Fatalf("两页合计应得 3 张（去重后）：%+v", items)
	}
	if items[0].ID != "a1" || items[0].Year != 2020 || items[0].Size != 10 {
		t.Fatalf("首张字段不对：%+v", items[0])
	}
	if items[1].ID != "a2" || items[1].Year != 2018 || items[1].Name != "第二张" {
		t.Fatalf("mid/name/publicTime 兜底不对：%+v", items[1])
	}
	if got := QqAlbumListBySinger(runtimeFromObj(map[string]any{}), "", 8); got != nil {
		t.Fatalf("空歌手 mid 应返回 nil：%+v", got)
	}
}

func TestQqAlbumListBySingerClipsToLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"req_0":{"data":{"total":0,"albumList":[
			{"albumMid":"a1"},{"albumMid":"a2"},{"albumMid":"a3"}]}}}`))
	}))
	defer srv.Close()
	withQQAlbumEndpoints(t, srv.URL)

	items := QqAlbumListBySinger(runtimeFromObj(map[string]any{}), "sm", 2)
	if len(items) != 2 {
		t.Fatalf("应按 limit 截断：%+v", items)
	}
}

func TestQqAlbumListBySingerDefaultLimit(t *testing.T) {
	for _, limit := range []int{0, -5} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"req_0":{"data":{"total":2,"albumList":[{"albumMid":"a1"},{"albumMid":"a2"}]}}}`))
		}))
		withQQAlbumEndpoints(t, srv.URL)
		items := QqAlbumListBySinger(runtimeFromObj(map[string]any{}), "sm", limit)
		srv.Close()
		if len(items) != 2 {
			t.Fatalf("limit=%d 时应按平台默认返回专辑，实际 %+v", limit, items)
		}
	}
}

func TestQqAlbumSearchUsesSmartboxAlbumsThenSongFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/smartbox_new.fcg"):
			if r.URL.Query().Get("key") == "albumonly" {
				_, _ = w.Write([]byte(`{"data":{"album":{"itemlist":[
					{"mid":"al1","name":"专辑一","singer":"歌手"},
					{"mid":"al2","name":"专辑二","singer":"歌手"}]}}}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":{"song":{"itemlist":[
				{"mid":"s1","id":"100","name":"歌","singer":"歌手"}]}}}`))
		case strings.HasSuffix(r.URL.Path, "/fcg_play_single_song.fcg"):
			_, _ = w.Write([]byte(`{"data":[{"album":{"mid":"fal1","name":"补位专辑"},"singer":[{"name":"歌手","mid":"sm"}]}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	withQQAlbumEndpoints(t, srv.URL)

	got := QqAlbumSearch(runtimeFromObj(map[string]any{}), "albumonly", 8)
	if len(got) != 2 || got[0].ID != "al1" || got[1].Name != "专辑二" {
		t.Fatalf("smartbox 专辑解析不对：%+v", got)
	}
	// 只有歌没有专辑：应走「歌 → 专辑」补位
	got = QqAlbumSearch(runtimeFromObj(map[string]any{}), "songonly", 8)
	if len(got) != 1 || got[0].ID != "fal1" || got[0].Artist != "歌手" {
		t.Fatalf("歌转专辑补位不对：%+v", got)
	}
}

func TestQqArtistAlbumsMatchesSingerThenListsAlbums(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/smartbox_new.fcg"):
			_, _ = w.Write([]byte(`{"data":{"song":{"itemlist":[
				{"mid":"s1","id":"100","name":"歌","singer":"别人"},
				{"mid":"s2","id":"101","name":"歌","singer":"目标歌手"}]}}}`))
		case strings.HasSuffix(r.URL.Path, "/fcg_play_single_song.fcg"):
			if r.URL.Query().Get("songmid") == "s2" {
				_, _ = w.Write([]byte(`{"data":[{"album":{"mid":"am"},"singer":[{"name":"目标歌手","mid":"sm"}]}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"album":{"mid":"other"},"singer":[{"name":"别人","mid":"osm"}]}]}`))
		case strings.HasSuffix(r.URL.Path, "/musicu.fcg"):
			_, _ = w.Write([]byte(`{"req_0":{"data":{"albumList":[{"albumMid":"x1","albumName":"专辑一"}]}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	withQQAlbumEndpoints(t, srv.URL)

	got := QqArtistAlbums(runtimeFromObj(map[string]any{}), "目标歌手", 5)
	if len(got) != 1 || got[0].ID != "x1" {
		t.Fatalf("应跳过歌手不符的候选再抓专辑：%+v", got)
	}
	if got := QqArtistAlbums(runtimeFromObj(map[string]any{}), "", 5); got != nil {
		t.Fatalf("空歌手名应返回 nil：%+v", got)
	}
}
