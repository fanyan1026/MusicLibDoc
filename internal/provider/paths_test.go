package provider

// 请求构造 / 响应解析 / Cookie 解析 / 错误分类的路径测试。
//
// 这些函数是「平台返回什么就信什么」的唯一关口：解析错了会把脏数据写进曲库，
// 分类错了会把 401/风控当成「平台没有歌词」。测试只跑本地 httptest 与纯函数，
// 不访问任何外网。

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestTsNormalKeyHandlesBrokenInput(t *testing.T) {
	if got := tsNormalKey("1", "2.5"); got != "62.500" {
		t.Fatalf("tsNormalKey(1,2.5)=%q", got)
	}
	// 平台偶尔给出空/非法时间片段，不能让整行译文错位，统一退化为 0。
	if got := tsNormalKey("x", "y"); got != "0.000" {
		t.Fatalf("非法时间片段应退化为 0，实际 %q", got)
	}
}

// 翻译行时间戳精度与原文不同也必须对位（QQ 省略毫秒、网易云带两位小数）。
func TestMergeTranslationMatchesDifferentPrecision(t *testing.T) {
	lyric := "[00:01]第一句\n[00:03]第二句"
	trans := "[00:01.000]line one\n[00:03.00]line two"
	out := MergeTranslation(lyric, trans)
	want := "[00:01]第一句\nline one\n[00:03]第二句\nline two"
	if out != want {
		t.Fatalf("合并结果\n%q\n应为\n%q", out, want)
	}
}

func TestParseNeteaseSongs(t *testing.T) {
	body := []byte(`{"code":200,"result":{"songs":[{"id":1,"name":"x"}]}}`)
	songs := parseNeteaseSongs(body)
	if len(songs) != 1 || core.Str(songs[0]["name"]) != "x" {
		t.Fatalf("搜索结果解析失败：%#v", songs)
	}
	if got := parseNeteaseSongs([]byte("not json")); got != nil {
		t.Fatalf("非法响应应返回 nil，实际 %#v", got)
	}
}

func TestLrclibItemAndDuration(t *testing.T) {
	it := lrclibItem(map[string]interface{}{
		"id": 7, "trackName": "歌", "artistName": "手", "albumName": "辑",
		"duration": 210.4, "syncedLyrics": "[00:01]a",
	})
	if it.Source != "LRCLIB" || it.ID != "7" || it.Title != "歌" || it.Artist != "手" || it.Album != "辑" {
		t.Fatalf("字段映射不符：%#v", it)
	}
	if !it.HasSync || it.Text == "" {
		t.Fatalf("有 syncedLyrics 时应判为带时间轴：%#v", it)
	}
	if got := lrclibItem(map[string]interface{}{"id": 8}); got.HasSync {
		t.Fatal("没有 syncedLyrics 时不应判为带时间轴")
	}

	cases := []struct {
		d    float64
		want string
	}{
		{0, ""},   // 没时长就别传，否则 LRCLIB 会按 0 秒匹配
		{0.4, ""}, // 小于 1 秒的脏数据同样不传
		{210.6, "211"},
		{3601, ""}, // 超过 1 小时说明是脏数据
	}
	for _, c := range cases {
		if got := lrclibDuration(model.Track{Duration: c.d}); got != c.want {
			t.Errorf("lrclibDuration(%v)=%q，应为 %q", c.d, got, c.want)
		}
	}
}

// diagErr 只该收「平台故障」：404/204 是「平台没这首歌」，不能报成故障；
// Runtime 未派生 WithDiag 时也不能 panic。
func TestDiagErrClassification(t *testing.T) {
	diagErr(nil, "netease", errors.New("x"))
	rt := runtimeFromObj(map[string]any{})
	diagErr(rt, "netease", errors.New("x")) // 没有诊断收集器：静默丢弃
	diagErr(rt, "netease", nil)
	diagErr(rt, "netease", errors.New("HTTP 404"))

	rt = rt.WithDiag()
	diagErr(rt, "qq", errors.New("HTTP 204"))
	if len(rt.DiagList()) != 0 || len(rt.DiagItems()) != 0 {
		t.Fatalf("404/204 不应进诊断：%v %v", rt.DiagList(), rt.DiagItems())
	}
	diagErr(rt, "qq", errors.New("HTTP 502"))
	errs, items := rt.DiagSnapshotAndClear()
	if len(errs) != 1 || !strings.Contains(core.Str(errs[0]), "qq") {
		t.Fatalf("诊断文本=%v", errs)
	}
	if len(items) != 1 || core.Str(items[0]["error_code"]) != "provider_unavailable" {
		t.Fatalf("诊断明细=%v", items)
	}
	// 清空之后诊断收集器已移除，再取必须是空而不是残留。
	if len(rt.DiagList()) != 0 {
		t.Fatal("快照后诊断应为空")
	}
	if len(((*Runtime)(nil)).DiagList()) != 0 || len(((*Runtime)(nil)).DiagItems()) != 0 {
		t.Fatal("nil 运行时应返回空诊断")
	}
}

// Runtime.WithContext 返回绑定任务 ctx 的浅拷贝，不污染原运行时；
// 取消后 ContextErr 反映任务状态，不需要全局注册表清理。
func TestRuntimeContextLifecycle(t *testing.T) {
	orig := runtimeFromObj(map[string]any{"providers": map[string]any{"netease": true}})
	ctx, cancel := context.WithCancel(context.Background())
	cp := orig.WithContext(ctx)
	if orig.Context() == ctx {
		t.Fatal("WithContext 不应污染原运行时")
	}
	if Ctx(cp) != ctx {
		t.Fatal("Ctx 应取回绑定的任务上下文")
	}
	if err := ContextErr(cp); err != nil {
		t.Fatalf("未取消时 ContextErr 应为 nil：%v", err)
	}
	if !ProviderOn(cp, "netease") || !ProviderOn(orig, "netease") {
		t.Fatal("派生运行时必须保留配置快照")
	}
	cancel()
	if !errors.Is(ContextErr(cp), context.Canceled) {
		t.Fatalf("取消后 ContextErr 应返回 Canceled：%v", ContextErr(cp))
	}
	if ContextErr(orig) != nil {
		t.Fatal("原运行时不受派生上下文取消影响")
	}
	if Ctx(nil) == nil {
		t.Fatal("未绑定任务时应回退到 Background")
	}
	if ContextErr(nil) != nil {
		t.Fatal("未绑定任务时 ContextErr 应为 nil")
	}
}

func TestQqBaseQueryFields(t *testing.T) {
	q := QqBaseQuery(runtimeFromObj(map[string]any{}), "周杰伦")
	for k, want := range map[string]string{
		"key": "周杰伦", "format": "json", "g_tk": "5381", "platform": "yqq",
		"loginUin": "0", "hostUin": "0", "inCharset": "utf8", "outCharset": "utf-8",
	} {
		if got := q.Get(k); got != want {
			t.Errorf("%s=%q，应为 %q", k, got, want)
		}
	}
}

// Cookie 登录态体检的三个「不发请求」分支：空 Cookie、QQ 缺 uin。
// 这两种情况以前会照样打平台接口，既慢又必然失败。
func TestCookieHealthWithoutNetwork(t *testing.T) {
	if got := NeteaseCookieHealth(runtimeFromObj(map[string]any{}), "  "); got.State != "unset" || got.Code != "cookie_unset" {
		t.Fatalf("空 Cookie 应返回 unset：%+v", got)
	}
	if got := QqCookieHealth(runtimeFromObj(map[string]any{}), ""); got.State != "unset" {
		t.Fatalf("空 QQ Cookie 应返回 unset：%+v", got)
	}
	if got := QqCookieHealth(runtimeFromObj(map[string]any{}), "a=1; b=2"); got.State != "warn" || got.Code != "cookie_missing_uin" {
		t.Fatalf("缺 uin 应直接返回 warn：%+v", got)
	}
	if got := QqLoginUin(runtimeFromObj(map[string]any{"cookies": map[string]any{"qq": "uin=o4321"}})); got != "4321" {
		t.Fatalf("QqLoginUin=%q", got)
	}
}

// 平台客户端按「prefer_ipv4 + 规范化后的代理 + 超时」缓存：
// 同一个代理的不同写法必须复用同一个 Client，超过上限按最久未用淘汰。
func TestProviderClientCache(t *testing.T) {
	ResetClientCache()
	t.Cleanup(ResetClientCache)

	direct := ProviderClient(runtimeFromObj(map[string]any{}))
	if ProviderClient(runtimeFromObj(map[string]any{})) != direct {
		t.Fatal("同样的配置应复用同一个 Client")
	}
	if ClientCacheLen() != 1 {
		t.Fatalf("缓存条目=%d，应为 1", ClientCacheLen())
	}

	withSlash := ProviderClient(runtimeFromObj(map[string]any{"net": map[string]any{"proxy": "http://127.0.0.1:3128/"}}))
	noScheme := ProviderClient(runtimeFromObj(map[string]any{"net": map[string]any{"proxy": "127.0.0.1:3128"}}))
	if withSlash != noScheme {
		t.Fatal("末尾斜杠/省略协议的代理写法应命中同一个缓存条目")
	}
	if withSlash == direct {
		t.Fatal("走代理必须用不同的 Client（超时不同）")
	}
	if withSlash.Timeout != providerRequestTimeoutProxy {
		t.Fatalf("代理超时=%v，应为 %v", withSlash.Timeout, providerRequestTimeoutProxy)
	}
	if direct.Timeout != providerRequestTimeout {
		t.Fatalf("直连超时=%v，应为 %v", direct.Timeout, providerRequestTimeout)
	}

	// 灌满缓存：条目数不得超过上限。
	for i := 0; i < ClientCacheMax+4; i++ {
		ProviderClient(runtimeFromObj(map[string]any{"net": map[string]any{"proxy": "http://10.0.0." + core.Str(i) + ":8080"}}))
	}
	if n := ClientCacheLen(); n > ClientCacheMax {
		t.Fatalf("缓存条目=%d，超过上限 %d", n, ClientCacheMax)
	}
	// 反复命中同一个 key 不应让缓存膨胀，且能命中已有条目。
	again := ProviderClient(runtimeFromObj(map[string]any{"net": map[string]any{"proxy": "http://127.0.0.1:3128/"}}))
	if ClientCacheGet("true|http://127.0.0.1:3128|12s") != again {
		t.Fatal("缓存 key 应包含规范化后的代理与超时")
	}
}

func TestProviderTransportModes(t *testing.T) {
	p := &url.URL{Scheme: "http", Host: "10.0.0.9:3128"}
	defaultDial := reflect.ValueOf(http.DefaultTransport.(*http.Transport).DialContext).Pointer()

	tr := ProviderTransport(false, p)
	if tr.Proxy == nil {
		t.Fatal("有代理时必须使用固定代理")
	}
	if reflect.ValueOf(tr.DialContext).Pointer() != defaultDial {
		t.Fatal("走代理时不能强制 tcp4：代理本身可能只有 IPv6")
	}
	// 代理 + prefer_ipv4 同时存在时也以代理为准（强制 tcp4 会连不上 IPv6 代理）。
	if reflect.ValueOf(ProviderTransport(true, p).DialContext).Pointer() != defaultDial {
		t.Fatal("走代理时优先 IPv4 不应改写拨号函数")
	}
	tr4 := ProviderTransport(true, nil)
	if reflect.ValueOf(tr4.DialContext).Pointer() == defaultDial {
		t.Fatal("直连 + 优先 IPv4 时应替换拨号函数")
	}
	if tr4.Proxy == nil {
		t.Fatal("直连也应保留环境变量代理支持")
	}
}

// throttleHostCtx：非法地址不做限速；同一主机的第二次请求要等，
// 等待期间任务取消必须立刻返回 ctx.Err 而不是干等满间隔。
func TestThrottleHostCtx(t *testing.T) {
	hostMu.Lock()
	hostLast = map[string]time.Time{}
	hostMu.Unlock()

	if err := throttleHostCtx(context.Background(), "::bad::"); err != nil {
		t.Fatalf("非法地址不应报错：%v", err)
	}
	href := "https://music.163.com/api/x"
	if err := throttleHostCtx(context.Background(), href); err != nil {
		t.Fatalf("首次请求不该等待：%v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := throttleHostCtx(ctx, href); !errors.Is(err, context.Canceled) {
		t.Fatalf("等待期间取消应返回 Canceled，实际 %v", err)
	}
	// deferHost 的无效入参应被忽略，而不是把零值写进表里。
	head := hostLast["music.163.com"]
	deferHost("::bad::", time.Minute)
	deferHost("https://music.163.com/", 0)
	if !hostLast["music.163.com"].Equal(head) {
		t.Fatal("无效退避参数不应改动主机时间表")
	}
	// 带端口/大小写不同的 URL 必须归并到同一个纯主机名键，且在途取消要回滚预占槽位。
	hostMu.Lock()
	hostLast = map[string]time.Time{}
	hostMu.Unlock()
	if err := throttleHostCtx(context.Background(), "https://music.163.com:443/api/x"); err != nil {
		t.Fatalf("首次请求不该等待：%v", err)
	}
	hostMu.Lock()
	head = hostLast["music.163.com"]
	hostMu.Unlock()
	if head.IsZero() {
		t.Fatal("带端口 URL 应按纯主机名记账")
	}
	waitCtx, cancelWait := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancelWait()
	if err := throttleHostCtx(waitCtx, "https://MUSIC.163.COM:8443/api/y"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("等待超时应返回 DeadlineExceeded，实际 %v", err)
	}
	hostMu.Lock()
	gotHead := hostLast["music.163.com"]
	_, hasPortKey := hostLast["music.163.com:8443"]
	hostMu.Unlock()
	if hasPortKey {
		t.Fatal("节流键不应包含端口")
	}
	if !gotHead.Equal(head) {
		t.Fatalf("取消后应回滚预占槽位，got=%v want=%v", gotHead, head)
	}
}

// HttpGetCtx 的状态码分类：2xx 返回正文；4xx 直接失败；3xx 已由回归用例覆盖；
// 取消后不能再发请求。
func TestHttpGetCtxStatusClassification(t *testing.T) {
	var gotCookie, gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCookie = r.Header.Get("Cookie")
		gotUA = r.Header.Get("User-Agent")
		if r.URL.Path == "/missing" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	body, err := HttpGetCtx(context.Background(), runtimeFromObj(map[string]any{}), srv.URL+"/ok", map[string]string{"X-Test": "1"}, "a=1")
	if err != nil || string(body) != `{"ok":true}` {
		t.Fatalf("2xx 应返回正文：%q %v", body, err)
	}
	if gotCookie != "a=1" {
		t.Fatalf("Cookie 未透传：%q", gotCookie)
	}
	if !strings.HasPrefix(gotUA, "MusicLibDoc/") {
		t.Fatalf("UA 未设置：%q", gotUA)
	}

	if _, err := HttpGetCtx(context.Background(), runtimeFromObj(map[string]any{}), srv.URL+"/missing", nil, ""); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("404 应直接失败，实际 %v", err)
	}
	if _, err := HttpGetCtx(context.Background(), runtimeFromObj(map[string]any{}), "http://[::1", nil, ""); err == nil {
		t.Fatal("非法 URL 应报错")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := HttpGetCtx(ctx, runtimeFromObj(map[string]any{}), srv.URL+"/ok", nil, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消后不应发请求：%v", err)
	}
}

// getFirstOKCtx 依序换 CDN：前面的地址失败就试下一个，全都失败才返回最后一个错误。
func TestGetFirstOKTriesNextHost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	body, err := GetFirstOK(runtimeFromObj(map[string]any{}), []string{"http://[::1", srv.URL + "/a"}, nil, "")
	if err != nil || string(body) != "ok" {
		t.Fatalf("第一个地址失败后应换下一个：%q %v", body, err)
	}
	if _, err := GetFirstOK(runtimeFromObj(map[string]any{}), nil, nil, ""); err == nil || err.Error() != "no host" {
		t.Fatalf("空地址列表应报 no host，实际 %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := getFirstOKCtx(ctx, runtimeFromObj(map[string]any{}), []string{srv.URL}, nil, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消后不应尝试下一个地址：%v", err)
	}
}

// PostJSONCtx 的请求形态与状态码分类（QQ 歌词走的就是这条路径）。
func TestPostJSONCtxRequestShape(t *testing.T) {
	var gotMethod, gotCT, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotCT = r.Method, r.Header.Get("Content-Type")
		buf := make([]byte, r.ContentLength)
		_, _ = r.Body.Read(buf)
		gotBody = string(buf)
		if r.URL.Path == "/bad" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"req_0":{"data":{"lyric":"x"}}}`))
	}))
	defer srv.Close()

	body, err := PostJSONCtx(context.Background(), runtimeFromObj(map[string]any{}), srv.URL+"/q", []byte(`{"a":1}`), map[string]string{"Referer": "r"}, "")
	if err != nil || !strings.Contains(string(body), "req_0") {
		t.Fatalf("200 应返回正文：%q %v", body, err)
	}
	if gotMethod != http.MethodPost || gotCT != "application/json" || gotBody != `{"a":1}` {
		t.Fatalf("请求形态不符：%s %s %q", gotMethod, gotCT, gotBody)
	}
	if _, err := PostJSONCtx(context.Background(), runtimeFromObj(map[string]any{}), srv.URL+"/bad", []byte("{}"), nil, ""); err == nil || !strings.Contains(err.Error(), "400") {
		t.Fatalf("400 应直接失败，实际 %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := PostJSONCtx(ctx, runtimeFromObj(map[string]any{}), srv.URL+"/q", nil, nil, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消后不应发请求：%v", err)
	}
}

// 取消已经发生时不联网也要走同一条 ctx 检查：这是「取消任务立刻停」的保证。
func TestNetworkHelpersHonorCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := MusicBrainzArtistCtx(ctx, runtimeFromObj(map[string]any{}), "周杰伦"); !errors.Is(err, context.Canceled) {
		t.Fatalf("MusicBrainz 应继承取消：%v", err)
	}
	if _, err := NeteaseArtistLookupCtx(ctx, runtimeFromObj(map[string]any{}), "周杰伦"); !errors.Is(err, context.Canceled) {
		t.Fatalf("歌手搜索应继承取消：%v", err)
	}
	if _, err := MusicBrainzArtistInfoCtx(ctx, runtimeFromObj(map[string]any{}), "  "); err == nil || err.Error() != "艺人名为空" {
		t.Fatalf("空艺人名应在发请求前被拒：%v", err)
	}
}

// 歌词源入口在不该联网时的分支：已有关闭开关、未知来源、空 id。
func TestLyricEntryPointsWithoutNetwork(t *testing.T) {
	if got := SearchNetease(runtimeFromObj(map[string]any{"providers": map[string]any{"netease": false}}), model.Track{Title: "x"}, 5); got != nil {
		t.Fatalf("关闭网易云后不应检索：%v", got)
	}
	if got := SearchQQ(runtimeFromObj(map[string]any{"providers": map[string]any{"qq": false}}), model.Track{Title: "x"}, 5); got != nil {
		t.Fatalf("关闭 QQ 后不应检索：%v", got)
	}
	cfg := runtimeFromObj(map[string]any{"providers": map[string]any{"netease": false, "qq": false, "kuwo": false}, "lrclib": map[string]any{"enabled": false}})
	if got := SearchAll(model.Track{Title: "x"}, cfg, 0); len(got) != 0 {
		t.Fatalf("所有源关闭时不应有候选：%v", got)
	}
	if got, err := QqLyricEx(runtimeFromObj(map[string]any{}), ""); got != "" || err != nil {
		t.Fatalf("空 songmid 应返回空串且无错误：%q %v", got, err)
	}
	if got := QqLyric(runtimeFromObj(map[string]any{}), ""); got != "" {
		t.Fatalf("QqLyric 空 id=%q", got)
	}
	c := &Candidate{Source: "未知源", Text: "已有正文"}
	if text, err := EnsureLyricEx(runtimeFromObj(map[string]any{}), c); text != "已有正文" || err != nil {
		t.Fatalf("已有正文不应再请求：%q %v", text, err)
	}
	c = &Candidate{Source: "未知源"}
	if text, err := EnsureLyricEx(runtimeFromObj(map[string]any{}), c); text != "" || err != nil {
		t.Fatalf("未知来源应返回空正文且无错误：%q %v", text, err)
	}
	if text := EnsureLyric(runtimeFromObj(map[string]any{}), c); text != "" {
		t.Fatalf("EnsureLyric 未知来源=%q", text)
	}
}

// 封面入口的安全门：空地址、内网地址直接拒绝，不发请求。
func TestFetchCoverImageRejectsUnsafeTargets(t *testing.T) {
	if got := FetchCoverImage(runtimeFromObj(map[string]any{}), ""); got != nil {
		t.Fatalf("空地址应返回 nil：%v", got)
	}
	for _, u := range []string{"http://127.0.0.1/c.jpg", "file:///c.jpg", "http://user:pass@example.com/c.jpg"} {
		if got := FetchCoverImage(runtimeFromObj(map[string]any{}), u); got != nil {
			t.Fatalf("%s 应被拒绝，实际拿到 %d 字节", u, len(got))
		}
	}
	if got := PlatformAlbumCoverURL(runtimeFromObj(map[string]any{}), model.Album{Source: "网易云"}); got != "" {
		t.Fatalf("缺专辑 id 应返回空：%q", got)
	}
	if got := PlatformAlbumCoverURL(runtimeFromObj(map[string]any{}), model.Album{Source: "lrclib", PlatformID: "1"}); got != "" {
		t.Fatalf("不认识的平台不应拼地址：%q", got)
	}
}

// CheckExternalURL 对字面量公网 IP 直接放行（不做 DNS），这是唯一能不联网验证的成功分支。
func TestCheckExternalURLAcceptsPublicIPLiteral(t *testing.T) {
	if err := CheckExternalURL("https://8.8.8.8/a.jpg"); err != nil {
		t.Fatalf("公网 IP 字面量应放行：%v", err)
	}
	if err := CheckExternalURL("ftp://8.8.8.8/a.jpg"); err == nil {
		t.Fatal("非 http(s) 协议应拒绝")
	}
	if err := CheckExternalURL("http:///nohost"); err == nil {
		t.Fatal("缺少主机名应拒绝")
	}
}

// dialChecked 自己解析并校验目标：格式错误与本机地址在拨号前就被拒绝。
func TestDialCheckedRejectsBeforeDial(t *testing.T) {
	if _, err := dialChecked(context.Background(), "tcp", "no-port"); !errors.Is(err, ErrUnsafeURL) {
		t.Fatalf("地址格式错误应返回 ErrUnsafeURL：%v", err)
	}
	if _, err := dialChecked(context.Background(), "tcp", "127.0.0.1:80"); !errors.Is(err, ErrUnsafeURL) {
		t.Fatalf("本机地址应被拒绝：%v", err)
	}
	if _, err := dialChecked(context.Background(), "tcp", "[::1]:80"); !errors.Is(err, ErrUnsafeURL) {
		t.Fatalf("IPv6 回环应被拒绝：%v", err)
	}
}

// 源开关的细节分支：lrclib 显式 enabled=true 时要真的打开。
func TestProviderOnLrclibExplicitEnable(t *testing.T) {
	cfg := runtimeFromObj(map[string]any{"providers": map[string]any{"lrclib": false}, "lrclib": map[string]any{"enabled": true}})
	if !ProviderOn(cfg, "lrclib") {
		t.Fatal("lrclib.enabled=true 应优先生效")
	}
	if !ProviderOn(runtimeFromObj(map[string]any{"lrclib": map[string]any{"enabled": true}}), "netease") {
		t.Fatal("未配置 providers 时默认开启")
	}
}
