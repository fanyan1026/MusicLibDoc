package albummeta

// 专辑检索/详情这一层此前 0%，是整包覆盖率低的主要原因：它们决定「专辑名、
// 曲目表、年份、碟数」四个字段能不能从平台正确解析出来，也是核对与整理
// 路径判断的依据。用例通过把 provider 的入口变量指到本地测试服务器完成，
// 全程不联网。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/provider"
)

// resetAlbumMetaCaches 清空检索/详情/歌手缓存，避免用例之间互相污染。
func resetAlbumMetaCaches() {
	AlbumSearchCacheMu.Lock()
	AlbumSearchCache = map[string]AlbumSearchHit{}
	AlbumSearchCacheMu.Unlock()

	DetailMu.Lock()
	DetailCache = map[string]*cacheEntry{}
	DetailMu.Unlock()

	AlbumDetailCacheMu.Lock()
	AlbumDetailCache = map[string]AlbumDetailHit{}
	AlbumDetailCacheMu.Unlock()

	artistAlbumsMu.Lock()
	artistAlbumsCache = map[string]artistAlbumsHit{}
	artistAlbumsMu.Unlock()
}

// withAlbumEndpoints 把网易云与 QQ 的入口全部指到本地测试服务器。
// 同时替 Logf 装一个空实现：本包的 Logf 由 main 装配，单跑测试时是 nil，
// 走到「所有入口都失败」的 WARN 分支会直接空指针 panic。
func withAlbumEndpoints(t *testing.T, base string) {
	t.Helper()
	origHosts := provider.NeteaseHosts
	origAlbumInfo := provider.QQAlbumInfoURL
	origMusicu := provider.QQMusicu
	origSingle := provider.QQSingleSong
	origSmartbox := provider.QQSmartbox
	origLogf := Logf

	provider.NeteaseHosts = []string{base}
	provider.QQAlbumInfoURL = base + "/albuminfo"
	// 导出别名只是值拷贝，包内 QqSmartboxItems 读的是小写变量，
	// 两边都要注入，否则 smartbox 会真的去连线上接口。
	restoreQQ := provider.SetQQEntrypointsForTest(base+"/musicu", base+"/singlesong", base+"/smartbox")
	provider.QQMusicu = base + "/musicu"
	provider.QQSingleSong = base + "/singlesong"
	provider.QQSmartbox = base + "/smartbox"
	Logf = func(level, msg string) {}

	resetAlbumMetaCaches()
	t.Cleanup(func() {
		restoreQQ()
		provider.NeteaseHosts = origHosts
		provider.QQAlbumInfoURL = origAlbumInfo
		provider.QQMusicu = origMusicu
		provider.QQSingleSong = origSingle
		provider.QQSmartbox = origSmartbox
		Logf = origLogf
		resetAlbumMetaCaches()
	})
}

func TestNeteaseAlbumQueryParsesAlbums(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/api/search/get/web") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"code":200,"result":{"albums":[
			{"id":1001,"name":"第一张","size":12,"publishTime":915148800000,"artist":{"name":"某人"}},
			{"id":1002,"name":"第二张","size":10,"publishTime":0,"artist":{"name":"另一人"}}
		]}}`))
	}))
	defer srv.Close()
	withAlbumEndpoints(t, srv.URL)

	got := provider.NeteaseAlbumQuery(Obj{}, "第一张 某人", 8)
	if len(got) != 2 {
		t.Fatalf("应解析出两张专辑：%+v", got)
	}
	if got[0].Source != "网易云" || got[0].ID != "1001" || got[0].Name != "第一张" ||
		got[0].Artist != "某人" || got[0].Size != 12 {
		t.Fatalf("专辑字段映射错误：%+v", got[0])
	}
	// publishTime 是毫秒：1999 年
	if got[0].Year != 1999 {
		t.Fatalf("年份换算错误：%d", got[0].Year)
	}
	if got[1].Year != 0 {
		t.Fatalf("没有发布时间时年份应为 0：%d", got[1].Year)
	}
	// limit 截断
	if got := provider.NeteaseAlbumQuery(Obj{}, "第一张", 1); len(got) != 1 {
		t.Fatalf("limit 应截断：%+v", got)
	}
}

func TestNeteaseAlbumQueryFallsBack(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/api/search/get/web") {
			// 主入口返回 0 条：必须换 cloudsearch 再试
			_, _ = w.Write([]byte(`{"code":200,"result":{"albums":[]}}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/api/cloudsearch/pc") {
			_, _ = w.Write([]byte(`{"code":200,"result":{"albums":[{"id":2001,"name":"回退专辑","size":5}]}}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	withAlbumEndpoints(t, srv.URL)

	got := provider.NeteaseAlbumQuery(Obj{}, "随便", 8)
	if len(got) != 1 || got[0].Name != "回退专辑" {
		t.Fatalf("主入口空结果应回落到 cloudsearch：%+v", got)
	}
}

func TestAlbumSearchUsesCacheAndQueryFallback(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		q := r.URL.Query().Get("s")
		// 三档查询词（专辑名+歌手、专辑名、歌手）都查不到
		if strings.Contains(q, "没有这张") || q == "某人" {
			_, _ = w.Write([]byte(`{"code":200,"result":{"albums":[]}}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":200,"result":{"albums":[{"id":3001,"name":"目标专辑","size":9}]}}`))
	}))
	defer srv.Close()
	withAlbumEndpoints(t, srv.URL)

	cfg := Obj{}
	first := AlbumSearch(cfg, "某人", "目标专辑", 5)
	if len(first) != 1 || first[0].Name != "目标专辑" {
		t.Fatalf("应检索到目标专辑：%+v", first)
	}
	// 命中缓存：第二次不该再打接口
	before := calls
	second := AlbumSearch(cfg, "某人", "目标专辑", 5)
	if calls != before {
		t.Fatalf("10 分钟缓存内不该重复请求，实际多了 %d 次", calls-before)
	}
	if len(second) != 1 || second[0].ID != first[0].ID {
		t.Fatalf("缓存结果应一致：%+v", second)
	}
	// 查不到时按三档查询词依次试，最多 3 次
	calls = 0
	if got := AlbumSearch(cfg, "某人", "没有这张", 5); len(got) != 0 {
		t.Fatalf("查不到应返回空：%+v", got)
	}
	if calls > 6 {
		t.Fatalf("查询词最多 3 档，实际 %d 次", calls)
	}
}

func TestAlbumDetailNeteaseParsesSongsAndCaches(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		switch {
		case strings.HasSuffix(r.URL.Path, "/api/album/4001"):
			// 老入口被风控：业务错误码必须换下一个入口
			_, _ = w.Write([]byte(`{"code":-462}`))
		case strings.HasSuffix(r.URL.Path, "/api/v1/album/4001"):
			_, _ = w.Write([]byte(`{"album":{"name":"专辑名","artist":{"name":"歌手"},
				"publishTime":1577836800000,"size":3,
				"songs":[{"id":1,"name":"歌一","duration":195000},{"id":2,"name":"歌二","duration":480}]}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	withAlbumEndpoints(t, srv.URL)

	cfg := Obj{}
	d := AlbumDetailNetease(cfg, "4001")
	if d == nil {
		t.Fatal("应能拿到专辑详情")
	}
	if d.Name != "专辑名" || d.Artist != "歌手" || d.Year != 2020 || d.Size != 3 {
		t.Fatalf("详情字段错误：%+v", d)
	}
	if len(d.Songs) != 2 || d.Songs[0] != "歌一" {
		t.Fatalf("曲目表错误：%+v", d.Songs)
	}
	// 毫秒会被折算成秒；已经是秒的不再除
	if d.SongsMeta[0].Duration != 195 || d.SongsMeta[1].Duration != 480 {
		t.Fatalf("时长折算错误：%+v", d.SongsMeta)
	}
	// 12 小时缓存：第二次不再请求
	before := calls
	if d2 := AlbumDetailNetease(cfg, "4001"); d2 == nil || calls != before {
		t.Fatalf("命中详情缓存时不该再请求，多打了 %d 次", calls-before)
	}
}

func TestAlbumDetailNeteaseEmptyAndFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 200 但没有任何曲目：视为失败（不能当成功缓存 12 小时）
		_, _ = w.Write([]byte(`{"album":{"name":"空专辑"},"songs":[]}`))
	}))
	defer srv.Close()
	withAlbumEndpoints(t, srv.URL)

	if d := AlbumDetailNetease(Obj{}, "5001"); d != nil {
		t.Fatalf("0 曲目应返回 nil：%+v", d)
	}
	if d := AlbumDetailNetease(Obj{}, ""); d != nil {
		t.Fatal("空专辑 ID 必须返回 nil")
	}
}

func TestParseQQMusicuAlbumDetail(t *testing.T) {
	body := []byte(`{"req_0":{"data":{"basicInfo":{"albumName":"QQ 专辑","publishDate":"2015-06-01"},
		"songList":[{"name":"甲","mid":"m1","interval":180},{"name":"","mid":"m2","interval":200},
		{"name":"乙","mid":"m3","interval":210}]}}}`)
	d := provider.ParseQQMusicuAlbumDetail(body)
	if d == nil {
		t.Fatal("应能解析 musicu 专辑详情")
	}
	if d.Name != "QQ 专辑" || d.Year != 2015 || d.Size != 2 || d.Discs != 1 {
		t.Fatalf("字段错误：%+v", d)
	}
	if len(d.Songs) != 2 || d.Songs[0] != "甲" || d.Songs[1] != "乙" {
		t.Fatalf("空曲名应被跳过：%+v", d.Songs)
	}
	if d.SongsMeta[0].Duration != 180 {
		t.Fatalf("时长错误：%+v", d.SongsMeta[0])
	}
	if provider.ParseQQMusicuAlbumDetail([]byte(`nope`)) != nil {
		t.Fatal("坏 JSON 应返回 nil")
	}
}

func TestQqAlbumDetailInfoThenMusicuFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/albuminfo":
			_, _ = w.Write([]byte(`{"data":{"name":"老接口专辑","singername":"歌手","aDate":"2001-01-01",
				"total":2,"list":[{"songname":"一","songmid":"a","interval":150,"belongCD":"1"},
				{"title":"二","songmid":"b","interval":160,"belongCD":"2"}]}}`))
		case r.URL.Path == "/musicu":
			_, _ = w.Write([]byte(`{"req_0":{"data":{"basicInfo":{"albumName":"musicu 专辑","publishDate":"2010"},
				"songList":[{"name":"丙","mid":"c","interval":170}]}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	withAlbumEndpoints(t, srv.URL)

	d := provider.QqAlbumDetail(Obj{}, "mid1")
	if d == nil || d.Name != "老接口专辑" || d.Size != 2 || d.Discs != 2 {
		t.Fatalf("老接口解析错误：%+v", d)
	}
	if d.Songs[1] != "二" {
		t.Fatalf("songname 缺失时应回落 title：%+v", d.Songs)
	}
	// 空 mid：不请求
	if d := provider.QqAlbumDetail(Obj{}, ""); d != nil {
		t.Fatal("空专辑 mid 必须返回 nil")
	}
}

func TestQqAlbumDetailFallsBackToMusicu(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/albuminfo" {
			// 老接口没有数据：必须走 musicu
			_, _ = w.Write([]byte(`{"data":{}}`))
			return
		}
		_, _ = w.Write([]byte(`{"req_0":{"data":{"basicInfo":{"albumName":"musicu 专辑","publishDate":"2010"},
			"songList":[{"name":"丙","mid":"c","interval":170},{"name":"丁","mid":"d","interval":175}]}}}`))
	}))
	defer srv.Close()
	withAlbumEndpoints(t, srv.URL)

	d := provider.QqAlbumDetail(Obj{}, "mid2")
	if d == nil || d.Name != "musicu 专辑" || d.Year != 2010 || len(d.Songs) != 2 {
		t.Fatalf("musicu 回退解析错误：%+v", d)
	}
}

func TestQqSongDetail(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"album":{"mid":"amid","name":"专辑"},"singer":[{"name":"歌手","mid":"smid"}],"interval":180}]}`))
	}))
	defer srv.Close()
	withAlbumEndpoints(t, srv.URL)

	det := provider.QqSongDetail(Obj{}, "song1")
	if det == nil {
		t.Fatal("应能拿到单曲详情")
	}
	if det["album_mid"] != "amid" || det["singer_mid"] != "smid" || det["album_name"] != "专辑" {
		t.Fatalf("字段错误：%+v", det)
	}
	if det["duration"] != float64(180) {
		t.Fatalf("时长错误：%+v", det["duration"])
	}
	if got := provider.QqSongDetail(Obj{}, ""); got != nil {
		t.Fatal("空 songmid 必须返回 nil")
	}
}

func TestQqAlbumListBySingerPaging(t *testing.T) {
	var page int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page++
		var body map[string]interface{}
		_ = json.NewDecoder(r.Body).Decode(&body)
		param := body["req_0"].(map[string]interface{})["param"].(map[string]interface{})
		begin := int(param["begin"].(float64))
		if begin == 0 {
			_, _ = w.Write([]byte(`{"req_0":{"data":{"total":3,"albumList":[
				{"albumMid":"m1","albumName":"第一张","singerName":"歌手","totalNum":10,"publishDate":"2001-01-01"},
				{"mid":"m2","name":"第二张","singerName":"歌手","totalNum":8,"publishDate":"2002-01-01"}]}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"req_0":{"data":{"total":3,"albumList":[
			{"albumMid":"m3","albumName":"第三张","singerName":"歌手","totalNum":6,"publicTime":"2003-05-01"}]}}}`))
	}))
	defer srv.Close()
	withAlbumEndpoints(t, srv.URL)

	got := provider.QqAlbumListBySinger(Obj{}, "smid", 3)
	if len(got) != 3 {
		t.Fatalf("应翻页拿到 3 张：%+v", got)
	}
	if got[0].ID != "m1" || got[1].ID != "m2" || got[2].ID != "m3" {
		t.Fatalf("ID 映射错误：%+v", got)
	}
	if got[1].Name != "第二张" || got[1].Year != 2002 {
		t.Fatalf("mid/name 回落与年份错误：%+v", got[1])
	}
	if got[2].Year != 2003 {
		t.Fatalf("publicTime 回落失败：%+v", got[2])
	}
	if got := provider.QqAlbumListBySinger(Obj{}, "", 3); got != nil {
		t.Fatal("空歌手 mid 必须返回 nil")
	}
}

func TestQqAlbumSearchUsesSmartboxAlbumList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/smartbox" {
			_, _ = w.Write([]byte(`{"data":{"album":{"itemlist":[
				{"mid":"a1","name":"专辑一","singer":"歌手"},
				{"id":"a2","name":"专辑二","singer":"歌手"},
				{"mid":"a1","name":"重复","singer":"歌手"},
				{"mid":"a3","name":"专辑三","singer":"歌手"}]}}}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	withAlbumEndpoints(t, srv.URL)

	got := provider.QqAlbumSearch(Obj{}, "专辑", 4)
	if len(got) != 3 {
		t.Fatalf("重复 mid 应去重：%+v", got)
	}
	if got[1].ID != "a2" {
		t.Fatalf("mid 为空时应回落 id：%+v", got[1])
	}
	if got[0].Source != "QQ音乐" {
		t.Fatalf("来源错误：%+v", got[0])
	}
}

func TestDetailCachedTreatsEmptyAsFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"album":{"name":"空专辑","songs":[]}}`))
	}))
	defer srv.Close()
	withAlbumEndpoints(t, srv.URL)

	// 成功但 0 曲目：必须按失败处理（否则 has_detail 会长期为 false）
	if d := DetailCached(Obj{}, "netease", "6001"); d != nil {
		t.Fatalf("0 曲目不应作为成功结果返回：%+v", d)
	}
	// 失败只缓存 10 分钟，这里只验证缓存里存的是 nil（不是真的详情）
	AlbumDetailCacheMu.Lock()
	hit, ok := AlbumDetailCache["netease\x006001"]
	AlbumDetailCacheMu.Unlock()
	if !ok || hit.Det != nil {
		t.Fatalf("失败结果应缓存为 nil：ok=%v hit=%+v", ok, hit.Det)
	}
	// 有内容时正常返回
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"album":{"name":"有歌","songs":[{"id":1,"name":"歌","duration":120}]}}`))
	}))
	defer srv2.Close()
	withAlbumEndpoints(t, srv2.URL)
	if d := DetailCached(Obj{}, "netease", "6002"); d == nil || len(d.Songs) != 1 {
		t.Fatalf("正常详情应返回：%+v", d)
	}
}
