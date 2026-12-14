package provider

// 在线歌词源：LRCLIB / 网易云 / QQ 音乐（等值移植 1.8.38 的 core/providers.py）
//
// 与老版一致的关键点：
//   - 国内优先：网易云 → QQ → LRCLIB（LRCLIB 是境外服务，慢且易限流，放最后兜底）
//   - 候选取回时不带正文，正文按需 fetch_lyric（省请求、少触发风控）
//   - 打分公式 score_candidate：标题 .55 / 艺人 .27 / 时长 .18，含语言版惩罚
//   - 检索用「短名 + 文件名完整名」两档，混音/语言版本靠完整名才捞得回来
//   - 本地繁体元数据保留原文检索，并补充简体关键词；候选评分统一繁简
//   - 按 (source,id) 去重、按分数降序

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// searchDiag 收集本次检索中各平台的失败原因（与 1.8.38 search_all 的 errors 一致）。
// 通过 cfg["_diag"] 传入，只在本轮请求内使用，不会落盘。
type searchDiag struct {
	mu    sync.Mutex
	errs  []string
	items []Obj
}

func diagErr(cfg Obj, src string, err error) {
	if err == nil || cfg == nil {
		return
	}
	msg := err.Error()
	// HTTP 404/204 通常代表「这个平台没有这首歌」，不是故障，别在界面上报错
	if strings.Contains(msg, "HTTP 404") || strings.Contains(msg, "HTTP 204") {
		return
	}
	d, ok := cfg["_diag"].(*searchDiag)
	if !ok || d == nil {
		return
	}
	d.mu.Lock()
	d.errs = append(d.errs, fmt.Sprintf("%s: %v", src, err))
	d.items = append(d.items, Obj{
		"error_code":   "provider_unavailable",
		"error_params": core.Obj{"source": src, "detail": msg},
		"error":        fmt.Sprintf("%s: %v", src, err),
	})
	d.mu.Unlock()
}

// DiagItems 返回带 error_code / error_params 的逐项诊断，供接口 error_items 使用。
func DiagItems(cfg Obj) []Obj {
	out := []Obj{}
	if cfg == nil {
		return out
	}
	d, ok := cfg["_diag"].(*searchDiag)
	if !ok || d == nil {
		return out
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return append(out, d.items...)
}

func DiagList(cfg Obj) []interface{} {
	out := []interface{}{}
	if cfg == nil {
		return out
	}
	d, ok := cfg["_diag"].(*searchDiag)
	if !ok || d == nil {
		return out
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, e := range d.errs {
		out = append(out, e)
	}
	return out
}

// DiagSnapshotAndClear 一次性取走本轮诊断的纯文本列表和结构化明细，并清掉
// cfg["_diag"]。DiagItems 依赖 _diag，必须在 delete 之前取；把顺序固定在
// 这里，调用方就不会再出现「先删 _diag、error_items 恒空」的回归。
func DiagSnapshotAndClear(cfg Obj) ([]interface{}, []Obj) {
	errors := DiagList(cfg)
	items := DiagItems(cfg)
	if cfg != nil {
		delete(cfg, "_diag")
	}
	return errors, items
}

// providerDialer 使用的超时与请求总超时：普通接口 8 秒，走代理时放宽到 12 秒；
// 封面图片由独立的 60 秒预算控制（见 provider/cover.go）。
const (
	providerDialTimeout         = 30 * time.Second
	providerKeepAlive           = 30 * time.Second
	providerRequestTimeout      = 8 * time.Second
	providerRequestTimeoutProxy = 12 * time.Second
	providerCoverTimeout        = 60 * time.Second
)

var providerDialer = &net.Dialer{Timeout: providerDialTimeout, KeepAlive: providerKeepAlive}

// 勾选「优先 IPv4」时强制用 tcp4 拨号；部分 NAS 的 IPv6 出口不通，
// 否则 http.Transport 会先试 IPv6，白白耗掉整个超时。
func dialIPv4(ctx context.Context, network, addr string) (net.Conn, error) {
	return providerDialer.DialContext(ctx, "tcp4", addr)
}

func ProviderTransport(preferIPv4 bool, proxy *url.URL) *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = http.ProxyFromEnvironment
	if proxy != nil {
		tr.Proxy = http.ProxyURL(proxy)
	} else if preferIPv4 {
		// 只在直连时强制 tcp4；代理地址本身可能只有 IPv6，
		// 强制 tcp4 会连代理都连不上，所以走代理时交给默认拨号。
		tr.DialContext = dialIPv4
	}
	return tr
}

var (
	hostMu   sync.Mutex
	hostLast = map[string]time.Time{}
)

// 同一主机两次请求的最小间隔。平台接口 300ms 足够，但 MusicBrainz 公共接口
// 明确要求约 1 次/秒，之前跟其它主机共用 300ms，批量识别地区时几乎必然被限流。
func hostMinInterval(host string) time.Duration {
	switch {
	case strings.EqualFold(host, "musicbrainz.org"), strings.HasSuffix(strings.ToLower(host), ".musicbrainz.org"):
		return 1100 * time.Millisecond
	}
	return 300 * time.Millisecond
}

// throttleHostCtx 按主机各自的间隔排队：先算出还要等多久，再把「已预定的下一空档」
// 写回，多个并发请求因此不会同时冲出去。
// throttleHostCtx 与 throttleHost 同语义，但等待期间响应任务取消：
// 429 的 Retry-After 最长 60s，用 time.Sleep 会让「已取消」的任务继续挂着，
// 下载槽位也就迟迟不释放。
func throttleHostCtx(ctx context.Context, href string) error {
	u, err := url.Parse(href)
	if err != nil || u.Host == "" {
		return nil
	}
	hostMu.Lock()
	now := time.Now()
	wait := hostMinInterval(u.Host) - now.Sub(hostLast[u.Host])
	if wait > 0 {
		hostLast[u.Host] = now.Add(wait)
	} else {
		hostLast[u.Host] = now
	}
	hostMu.Unlock()
	if wait > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
	return nil
}

// deferHost 把某主机的下一次可用时间往后推，用于 429 的 Retry-After：
// 只让当前请求退避是不够的，同一批任务里的下一个请求要一起等。
func deferHost(href string, d time.Duration) {
	u, err := url.Parse(href)
	if err != nil || u.Host == "" || d <= 0 {
		return
	}
	until := time.Now().Add(d)
	hostMu.Lock()
	if until.After(hostLast[u.Host]) {
		hostLast[u.Host] = until
	}
	hostMu.Unlock()
}

// retryAfterDelay 读 429 的 Retry-After（秒数或 HTTP 日期），读不到给默认值。
// 上限 60 秒：对方写个离谱的日期也不能让任务干等半小时。
func retryAfterDelay(resp *http.Response, def time.Duration) time.Duration {
	const maxWait = 60 * time.Second
	d := def
	if v := strings.TrimSpace(resp.Header.Get("Retry-After")); v != "" {
		if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
			d = time.Duration(secs) * time.Second
		} else if t, err := http.ParseTime(v); err == nil {
			if until := time.Until(t); until > 0 {
				d = until
			}
		}
	}
	if d > maxWait {
		d = maxWait
	}
	if d <= 0 {
		d = def
	}
	return d
}

// 管理员可能在运行时反复改代理，缓存必须有上限，否则每个代理字符串都会
// 永久留下一个 Client 和它的空闲连接池。超过上限按最久未使用淘汰。
const providerClientCacheMax = 8

var (
	clientMu    sync.Mutex
	clientCache = map[string]*http.Client{}
	clientOrder []string
)

func touchClient(key string) {
	for i, k := range clientOrder {
		if k == key {
			clientOrder = append(clientOrder[:i], clientOrder[i+1:]...)
			break
		}
	}
	clientOrder = append(clientOrder, key)
}

func evictClientsLocked() {
	for len(clientCache) >= providerClientCacheMax && len(clientOrder) > 0 {
		old := clientOrder[0]
		clientOrder = clientOrder[1:]
		if c := clientCache[old]; c != nil {
			c.CloseIdleConnections()
			delete(clientCache, old)
		}
	}
}

func ProviderClient(cfg Obj) *http.Client {
	preferIPv4 := true
	proxy := ""
	if n, ok := cfg["net"].(Obj); ok {
		if b, ok := n["prefer_ipv4"].(bool); ok {
			preferIPv4 = b
		}
		proxy = strings.TrimSpace(core.Str(n["proxy"]))
	}
	var proxyURL *url.URL
	if proxy != "" {
		if !strings.Contains(proxy, "://") {
			proxy = "http://" + proxy
		}
		if u, err := url.Parse(proxy); err == nil {
			proxyURL = u
		}
	}
	proxyKey := ""
	if proxyURL != nil {
		pu := *proxyURL
		pu.Scheme = strings.ToLower(pu.Scheme)
		pu.Host = strings.ToLower(pu.Host)
		if pu.Path == "/" {
			pu.Path = ""
		}
		proxyKey = pu.String()
	}
	timeout := providerRequestTimeout
	if proxyURL != nil {
		timeout = providerRequestTimeoutProxy
	}
	// 用解析后的代理 URL 做 key：非法代理、省略 http://、末尾斜杠等写法
	// 不再各自占一个缓存槽，避免无意义的重复 Client。
	key := fmt.Sprintf("%t|%s|%s", preferIPv4, proxyKey, timeout)
	clientMu.Lock()
	defer clientMu.Unlock()
	if c := clientCache[key]; c != nil {
		touchClient(key)
		return c
	}
	evictClientsLocked()
	c := &http.Client{Timeout: timeout, Transport: ProviderTransport(preferIPv4, proxyURL)}
	clientCache[key] = c
	clientOrder = append(clientOrder, key)
	return c
}

// ---------------- 任务取消上下文 ----------------
// provider 层不依赖 main 的 Job。装配层在每个任务开始时用 WithCtx 把该任务的
// context 挂到「任务内专用」的 cfg 浅克隆上；这里所有 HTTP 入口用 ctxOf(cfg)
// 取回它，取消任务即可中断在途请求与重试等待。键值是普通字符串，且这份克隆
// 只用于任务内部，不会写回 config.json。
const requestCtxKey = "__mld_request_ctx"

var (
	requestCtxs   sync.Map // key(string) -> context.Context
	requestCtxSeq uint64
)

// WithCtx 返回带取消上下文的 cfg 浅克隆，以及任务结束时必须调用的清理函数
// （注销注册表，避免长跑服务里无限累积）。
func WithCtx(cfg Obj, ctx context.Context) (Obj, func()) {
	if cfg == nil {
		cfg = Obj{}
	}
	cp := make(Obj, len(cfg)+1)
	for k, v := range cfg {
		cp[k] = v
	}
	key := fmt.Sprintf("ctx-%d-%d", atomic.AddUint64(&requestCtxSeq, 1), time.Now().UnixNano())
	requestCtxs.Store(key, ctx)
	cp[requestCtxKey] = key
	return cp, func() { requestCtxs.Delete(key) }
}

func ctxOf(cfg Obj) context.Context {
	if cfg != nil {
		if key, ok := cfg[requestCtxKey].(string); ok {
			if v, ok := requestCtxs.Load(key); ok {
				if ctx, ok := v.(context.Context); ok {
					return ctx
				}
			}
		}
	}
	return context.Background()
}

func ContextErr(cfg Obj) error {
	return ctxOf(cfg).Err()
}

// Ctx 返回 cfg 绑定的任务上下文；没有绑定任务时等价于 context.Background()。
// 需要在已有 ctx 上再叠总预算的调用方（如专辑详情多入口抓取）用它派生，
// 这样取消任务能直接打断剩余入口，而不是把 20 秒预算走完。
func Ctx(cfg Obj) context.Context { return ctxOf(cfg) }

func HttpGet(cfg Obj, href string, headers map[string]string, cookie string) ([]byte, error) {
	return HttpGetCtx(ctxOf(cfg), cfg, href, headers, cookie)
}

func HttpGetCtx(ctx context.Context, cfg Obj, href string, headers map[string]string, cookie string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := throttleHostCtx(ctx, href); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, "GET", href, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "MusicLibDoc/2.0 (Go)")
		req.Header.Set("Accept", "application/json, text/plain, */*")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		// retry 只承载 429 的 Retry-After；传输层错误没有响应头可用，
		// 统一走下面的默认退避。等待必须放在「收到响应」之外：连不上/代理断开
		// 时也要等，否则两次请求会紧挨着打出去，反而更容易触发限流。
		retry := time.Duration(0)
		// 浅拷贝同一个 client（共享 Transport，不会新建连接池），只把重定向
		// 改成「原样返回」：入口 302 到登录页时能拿到 3xx 本身并明确报错，
		// 而不是跟随跳转后拿到 200 HTML、上层只报 JSON 解析失败。
		cl := *ProviderClient(cfg)
		cl.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		resp, err := cl.Do(req)
		if err != nil {
			lastErr = err
		} else {
			if resp.StatusCode == 429 {
				retry = retryAfterDelay(resp, time.Second)
				deferHost(href, retry)
			}
			body, readErr := io.ReadAll(io.LimitReader(resp.Body, CoverEmbedMax+1))
			resp.Body.Close() // #nosec G104 -- 只读响应体已读尽，Close 错误不影响业务结果
			if readErr != nil {
				lastErr = readErr
			} else if len(body) > CoverEmbedMax {
				lastErr = fmt.Errorf("响应体超过 %d 字节", CoverEmbedMax)
			} else if resp.StatusCode >= 300 && resp.StatusCode < 400 {
				// 3xx 不能再当成功：入口返回 302 登录页/跳转页时，上层只会看到
				// 「JSON 解析失败」，排查困难。这里直接带上 Location 报错。
				return nil, fmt.Errorf("HTTP %d 重定向（Location: %s），接口入口可能已变更或被风控拦截",
					resp.StatusCode, strings.TrimSpace(resp.Header.Get("Location")))
			} else if resp.StatusCode < 300 {
				return body, nil
			} else {
				lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
				if resp.StatusCode != 429 && resp.StatusCode < 500 {
					return nil, lastErr
				}
			}
		}
		if attempt == 0 {
			if retry <= 0 {
				retry = 400 * time.Millisecond
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(retry):
			}
		}
	}
	return nil, lastErr
}

// getFirstOK 依序试多个同源不同 CDN 的地址（NAS 到某个域名握手卡住时自动换下一个）。
func GetFirstOK(cfg Obj, hosts []string, headers map[string]string, cookie string) ([]byte, error) {
	return getFirstOKCtx(ctxOf(cfg), cfg, hosts, headers, cookie)
}

// getFirstOKCtx 每个候选请求都绑定任务的 ctx；任务取消后不再继续试下一个域名。
func getFirstOKCtx(ctx context.Context, cfg Obj, hosts []string, headers map[string]string, cookie string) ([]byte, error) {
	var err error
	for _, h := range hosts {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		var body []byte
		body, err = HttpGetCtx(ctx, cfg, h, headers, cookie)
		if err == nil {
			return body, nil
		}
	}
	if err == nil {
		err = fmt.Errorf("no host")
	}
	return nil, err
}

func ProviderOn(cfg Obj, name string) bool {
	p, ok := cfg["providers"].(Obj)
	if !ok {
		return true
	}
	if name == "lrclib" {
		if lr, ok := cfg["lrclib"].(Obj); ok {
			if b, ok := lr["enabled"].(bool); ok {
				return b
			}
		}
	}
	v, ok := p[name].(bool)
	if !ok {
		return true
	}
	return v
}

func ProviderCookie(cfg Obj, name string) string {
	c, ok := cfg["cookies"].(Obj)
	if !ok {
		return ""
	}
	return core.Str(c[name])
}

// 外部平台的固定入口。放在这里是为了让 Referer、Origin、接口路径和
// 多入口候选共用同一份主机名，避免同一个域名在多个文件里各写一遍。
const (
	NeteaseWebBase    = "https://music.163.com"
	QQWebBase         = "https://y.qq.com"
	MusicBrainzWSBase = "https://musicbrainz.org/ws/2"

	// 项目自身地址，以及 GitHub Release 更新检查入口。
	ProjectURL             = "https://github.com/fanyan1026/MusicLibDoc"
	GitHubReleaseLatestURL = "https://api.github.com/repos/fanyan1026/MusicLibDoc/releases/latest"
)

// 下列入口是变量而非常量：单测需要把它们指到本地测试服务器，
// 才能在不联网的前提下覆盖平台解析分支（与 neteaseHosts 的做法一致）。
var (
	QQAlbumInfoURL = "https://c.y.qq.com/v8/fcg-bin/fcg_v8_album_info_cp.fcg"
	LRCLIBAPIBase  = "https://lrclib.net/api/"
)

func NeteaseHeaders() map[string]string {
	return map[string]string{
		"Referer": NeteaseWebBase + "/",
		"Origin":  NeteaseWebBase,
	}
}

func QqHeaders() map[string]string {
	return map[string]string{"Referer": QQWebBase + "/"}
}

// NeteaseHosts 是网易云的候选入口。导出为变量而不是私有常量，是为了让
// 上层包（如 albummeta）的单测也能把它指到本地测试服务器，验证解析分支。
var NeteaseHosts = []string{NeteaseWebBase, "https://interface.music.163.com",
	"https://interface3.music.163.com"}

func NeteaseURLs(path string) []string {
	var out []string
	for _, h := range NeteaseHosts {
		out = append(out, h+path)
	}
	return out
}

// ---------------- LRCLIB ----------------

func LrclibUA(cfg Obj) string {
	lr, _ := cfg["lrclib"].(Obj)
	if lr != nil {
		if c := core.Str(lr["contact"]); c != "" {
			return "MusicLibDoc/2.0 (" + c + ")"
		}
	}
	return "MusicLibDoc/2.0"
}

func lrclibItem(it map[string]interface{}) Candidate {
	return Candidate{
		Source: "LRCLIB", ID: core.Str(it["id"]), Title: core.Str(it["trackName"]),
		Artist: core.Str(it["artistName"]), Album: core.Str(it["albumName"]),
		Duration: core.NumOr(it["duration"], 0), Text: core.Str(it["syncedLyrics"]),
		HasSync: core.Str(it["syncedLyrics"]) != "",
	}
}

func lrclibDuration(track Obj) string {
	d := core.NumOr(track["duration"], 0)
	if d < 1 || d > 3600 {
		return ""
	}
	return strconv.Itoa(int(core.MathRound(d, 0)))
}

func searchLRCLIB(cfg Obj, track Obj, limit int) []Candidate {
	base := LRCLIBAPIBase
	hdrs := map[string]string{"User-Agent": LrclibUA(cfg)}
	dur := lrclibDuration(track)
	variants := core.TitleVariants(track)
	for i := len(variants) - 1; i >= 0; i-- {
		q := url.Values{}
		q.Set("track_name", variants[i])
		if a := core.Str(track["artist"]); a != "" {
			q.Set("artist_name", a)
		}
		if al := core.Str(track["album"]); al != "" {
			q.Set("album_name", al)
		}
		if dur != "" {
			q.Set("duration", dur)
		}
		body, err := HttpGet(cfg, base+"get?"+q.Encode(), hdrs, "")
		if err != nil {
			diagErr(cfg, "LRCLIB", err)
			continue
		}
		var it map[string]interface{}
		if err := json.Unmarshal(body, &it); err != nil {
			diagErr(cfg, "LRCLIB", err)
			continue
		}
		if core.Str(it["syncedLyrics"]) != "" {
			return []Candidate{lrclibItem(it)}
		}
	}
	q2 := url.Values{}
	if t := core.Str(track["title"]); t != "" {
		q2.Set("track_name", t)
	}
	if a := core.Str(track["artist"]); a != "" {
		q2.Set("artist_name", a)
	}
	body, err := HttpGet(cfg, base+"search?"+q2.Encode(), hdrs, "")
	if err != nil {
		store.Logf("WARN", "LRCLIB lookup failed: "+err.Error())
		diagErr(cfg, "LRCLIB", err)
		return nil
	}
	var items []map[string]interface{}
	if err := json.Unmarshal(body, &items); err != nil {
		diagErr(cfg, "LRCLIB", err)
		return nil
	}
	var out []Candidate
	for i, it := range items {
		if i >= limit {
			break
		}
		out = append(out, lrclibItem(it))
	}
	return out
}

// ---------------- 网易云 ----------------

func parseNeteaseSongs(body []byte) []map[string]interface{} {
	var res struct {
		Code   int `json:"code"`
		Result struct {
			Songs []map[string]interface{} `json:"songs"`
		} `json:"result"`
	}
	if json.Unmarshal(body, &res) != nil {
		return nil
	}
	return res.Result.Songs
}

func neteaseQuery(cfg Obj, q string, n int) []map[string]interface{} {
	v := url.Values{}
	v.Set("s", q)
	v.Set("type", "1")
	v.Set("offset", "0")
	v.Set("limit", strconv.Itoa(n))
	v.Set("total", "true")
	body, err := GetFirstOK(cfg, NeteaseURLs("/api/search/get/web?"+v.Encode()), NeteaseHeaders(),
		ProviderCookie(cfg, "netease"))
	if err == nil {
		if songs := parseNeteaseSongs(body); len(songs) > 0 {
			return songs
		}
	}
	body2, err2 := GetFirstOK(cfg, NeteaseURLs("/api/cloudsearch/pc?"+v.Encode()), NeteaseHeaders(),
		ProviderCookie(cfg, "netease"))
	if err2 != nil {
		diagErr(cfg, "netease", err2)
		return nil
	}
	return parseNeteaseSongs(body2)
}

func SearchNetease(cfg Obj, track Obj, limit int) []Candidate {
	if !ProviderOn(cfg, "netease") {
		return nil
	}
	n := limit
	if n < 8 {
		n = 8
	}
	var songs []map[string]interface{}
	seen := map[string]bool{}
	for i, tv := range core.TitleVariants(track) {
		if i > 0 {
			time.Sleep(150 * time.Millisecond)
		}
		q := strings.TrimSpace(tv + " " + core.Str(track["artist"]))
		for _, s := range neteaseQuery(cfg, q, n) {
			sid := core.Str(s["id"])
			if sid != "" && !seen[sid] {
				seen[sid] = true
				songs = append(songs, s)
			}
		}
		if len(songs) >= n {
			break
		}
	}
	var out []Candidate
	for i, s := range songs {
		if i >= n {
			break
		}
		dur := core.NumOr(s["duration"], 0)
		if dur == 0 {
			dur = core.NumOr(s["dt"], 0)
		}
		var artists []string
		if list, ok := s["artists"].([]interface{}); ok {
			for _, a := range list {
				if m, ok := a.(map[string]interface{}); ok {
					artists = append(artists, core.Str(m["name"]))
				}
			}
		} else if list, ok := s["ar"].([]interface{}); ok {
			for _, a := range list {
				if m, ok := a.(map[string]interface{}); ok {
					artists = append(artists, core.Str(m["name"]))
				}
			}
		}
		album := ""
		if m, ok := s["album"].(map[string]interface{}); ok {
			album = core.Str(m["name"])
		} else if m, ok := s["al"].(map[string]interface{}); ok {
			album = core.Str(m["name"])
		}
		out = append(out, Candidate{Source: "网易云", ID: core.Str(s["id"]), Title: core.Str(s["name"]),
			Artist: strings.Join(artists, "/"), Album: album, Duration: dur / 1000.0, HasSync: true})
	}
	return out
}

var tsHeadRe = regexp.MustCompile(`^\[(\d+):(\d+(?:\.\d+)?)\]`)

// tsNormalKey 把 LRC 时间戳规范化为统一精度的 key，避免网易云/QQ 的毫秒精度不一致
// （[00:01] vs [00:01.00] vs [00:01.000]）导致翻译行与原歌词无法对位。
// 返回总秒数的 3 位小数表示，如 "1.000"。
func tsNormalKey(mins, secs string) string {
	m, errM := strconv.Atoi(mins)
	s, errS := strconv.ParseFloat(secs, 64)
	if errM != nil {
		m = 0
	}
	if errS != nil {
		s = 0
	}
	return fmt.Sprintf("%.3f", float64(m)*60.0+s)
}

// mergeTranslation 把翻译行按时间戳插到原歌词对应行之后。
// 原歌词和翻译歌词的时间戳精度可能不一致（QQ trans 常省略毫秒，网易云 tlyric 带两位小数），
// 现已统一规范化为总秒数 key，不再要求字符串完全相等。
func MergeTranslation(lyric, trans string) string {
	if trans == "" {
		return lyric
	}
	idx := map[string]int{}
	lines := strings.Split(lyric, "\n")
	for i, ln := range lines {
		if m := tsHeadRe.FindStringSubmatch(strings.TrimSpace(ln)); m != nil {
			idx[tsNormalKey(m[1], m[2])] = i
		}
	}
	for _, ln := range strings.Split(trans, "\n") {
		m := tsHeadRe.FindStringSubmatch(strings.TrimSpace(ln))
		if m == nil {
			continue
		}
		key := tsNormalKey(m[1], m[2])
		if i, ok := idx[key]; ok {
			body := strings.TrimSpace(ln)
			body = strings.TrimSpace(tsHeadRe.ReplaceAllString(body, ""))
			if body != "" {
				lines = append(lines[:i+1], append([]string{body}, lines[i+1:]...)...)
				for k, v := range idx {
					if v > i {
						idx[k] = v + 1
					}
				}
				idx[key] = i + 1
			}
		}
	}
	return strings.Join(lines, "\n")
}

// neteaseLyricEx 与 neteaseLyric 相同，但把「网络/风控失败」和「平台确实没有
// 歌词」分开：前者返回 error，调用方可以标成可重试的失败而不是当成无歌词。
func neteaseLyricEx(cfg Obj, songID string) (string, error) {
	var lastErr error
	for _, level := range []string{"1", "3"} {
		v := url.Values{}
		v.Set("id", songID)
		v.Set("lv", level)
		v.Set("kv", "0")
		v.Set("tv", "-1")
		body, err := GetFirstOK(cfg, NeteaseURLs("/api/song/lyric?"+v.Encode()), NeteaseHeaders(),
			ProviderCookie(cfg, "netease"))
		if err != nil {
			lastErr = err
			continue
		}
		var res struct {
			Lrc struct {
				Lyric string `json:"lyric"`
			} `json:"lrc"`
			Tlyric struct {
				Lyric string `json:"lyric"`
			} `json:"tlyric"`
		}
		if json.Unmarshal(body, &res) != nil {
			lastErr = errors.New("网易云歌词响应解析失败")
			continue
		}
		lyric := strings.TrimSpace(res.Lrc.Lyric)
		if lyric != "" {
			return MergeTranslation(lyric, res.Tlyric.Lyric), nil
		}
	}
	return "", lastErr
}

func QqLoginUinFromCookie(ck string) string {
	re := regexp.MustCompile(`(?:^|;\s*)(?:uin|p_uin)=([^;]+)`)
	m := re.FindStringSubmatch(ck)
	if len(m) < 2 {
		return "0"
	}
	v := strings.TrimSpace(m[1])
	if decoded, err := url.QueryUnescape(v); err == nil {
		v = decoded
	}
	v = strings.TrimPrefix(strings.TrimSpace(v), "o")
	if v != "" {
		if _, err := strconv.ParseUint(v, 10, 64); err == nil {
			return v
		}
	}
	return "0"
}

func QqLoginUin(cfg Obj) string {
	return QqLoginUinFromCookie(ProviderCookie(cfg, "qq"))
}

// neteaseCookieHealth 检查网易云 Cookie 的登录态。
// CookieHealth 是一份 Cookie 登录态体检结果。Message 是中文兜底，
// Code/Params 供前端按 @api/<code> 本地化（昵称、ID 等动态值只放 Params）。
type CookieHealth struct {
	State   string
	Code    string
	Params  Obj
	Message string
}

// 匿名访问 /api/nuser/account/get 也返回 code=200，但 account/profile 为 null；
// 只有带上有效 MUSIC_U 才会返回账号资料，因此用它区分「有效」和「失效」。
func NeteaseCookieHealth(cfg Obj, cookie string) CookieHealth {
	ck := strings.TrimSpace(cookie)
	if ck == "" {
		return CookieHealth{State: "unset", Code: "cookie_unset", Message: "尚未填写，填写后可检测登录态"}
	}
	body, err := GetFirstOK(cfg, NeteaseURLs("/api/nuser/account/get"), NeteaseHeaders(), ck)
	if err != nil {
		return CookieHealth{State: "warn", Code: "cookie_probe_failed", Params: Obj{"detail": err.Error()},
			Message: "检测请求失败：" + err.Error()}
	}
	var res struct {
		Code    int `json:"code"`
		Account *struct {
			ID json.Number `json:"id"`
		} `json:"account"`
		Profile *struct {
			Nickname string `json:"nickname"`
		} `json:"profile"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return CookieHealth{State: "warn", Code: "cookie_bad_response", Message: "平台返回格式无法识别"}
	}
	if res.Code != 200 {
		return CookieHealth{State: "warn", Code: "cookie_platform_code", Params: Obj{"code": res.Code},
			Message: fmt.Sprintf("平台返回 code=%d", res.Code)}
	}
	if res.Account == nil {
		return CookieHealth{State: "bad", Code: "cookie_invalid", Message: "Cookie 未登录或已失效"}
	}
	id := strings.TrimSpace(res.Account.ID.String())
	if id == "" || id == "0" {
		return CookieHealth{State: "bad", Code: "cookie_invalid", Message: "Cookie 未登录或已失效"}
	}
	if res.Profile != nil && strings.TrimSpace(res.Profile.Nickname) != "" {
		name := strings.TrimSpace(res.Profile.Nickname)
		return CookieHealth{State: "ok", Code: "cookie_ok_nick", Params: Obj{"name": name, "id": id},
			Message: "登录有效：" + name + "（ID " + id + "）"}
	}
	return CookieHealth{State: "ok", Code: "cookie_ok_id", Params: Obj{"id": id},
		Message: "登录有效（ID " + id + "）"}
}

// qqMusicKeyCreatedAt 从 Cookie 里读 QQ 音乐登录密钥的创建时间（秒）。
func QqMusicKeyCreatedAt(ck string) int64 {
	m := regexp.MustCompile(`(?:^|;\s*)psrf_musickey_createtime=(\d+)`).FindStringSubmatch(ck)
	if len(m) < 2 {
		return 0
	}
	v, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0
	}
	return v
}

// qqCookieHealth 检查 QQ 音乐 Cookie 的登录态。
// QQ 音乐的 check_login / GetUserInfo 都不能稳定代表登录态：
// check_login 的 permit 是官方歌单权限，普通登录用户也会是 0；
// GetUserInfo 对部分有效 Web Cookie 会返回 500003。
// 网页 VIP 查询接口 SRFVipQuery_V2 只在带有效登录 Cookie 时返回 code=0，
// 匿名请求返回 code=1000，因此用它判断登录态。
func QqCookieHealth(cfg Obj, cookie string) CookieHealth {
	ck := strings.TrimSpace(cookie)
	if ck == "" {
		return CookieHealth{State: "unset", Code: "cookie_unset", Message: "尚未填写，填写后可检测登录态"}
	}
	uin := QqLoginUinFromCookie(ck)
	if uin == "0" {
		return CookieHealth{State: "warn", Code: "cookie_missing_uin", Message: "Cookie 缺少 uin / p_uin，无法验证登录态"}
	}
	payload, _ := json.Marshal(map[string]interface{}{
		"comm": map[string]interface{}{
			"ct": 24, "cv": 4747474, "format": "json", "inCharset": "utf-8",
			"outCharset": "utf-8", "platform": "yqq.json", "needNewCode": 1, "uin": uin,
		},
		"req_1": map[string]interface{}{
			"module": "userInfo.VipQueryServer",
			"method": "SRFVipQuery_V2",
			"param":  map[string]interface{}{"uin_list": []string{uin}},
		},
	})
	body, err := PostJSON(cfg, qqMusicu, payload, QqHeaders(), ck)
	if err != nil {
		return CookieHealth{State: "warn", Code: "cookie_probe_failed", Params: Obj{"detail": err.Error()},
			Message: "检测请求失败：" + err.Error()}
	}
	var res struct {
		Req struct {
			Code int `json:"code"`
			Data *struct {
				InfoMap map[string]json.RawMessage `json:"infoMap"`
			} `json:"data"`
		} `json:"req_1"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return CookieHealth{State: "warn", Code: "cookie_bad_response", Message: "平台返回格式无法识别"}
	}
	if res.Req.Code == 0 && res.Req.Data != nil && len(res.Req.Data.InfoMap) > 0 {
		return CookieHealth{State: "ok", Code: "cookie_ok_uin", Params: Obj{"uin": uin},
			Message: "登录有效（UIN " + uin + "）"}
	}
	if res.Req.Code == 1000 {
		return CookieHealth{State: "bad", Code: "cookie_invalid", Message: "Cookie 未登录或已失效"}
	}
	if res.Req.Code != 0 {
		return CookieHealth{State: "warn", Code: "cookie_platform_code", Params: Obj{"code": res.Req.Code},
			Message: fmt.Sprintf("平台返回 code=%d", res.Req.Code)}
	}
	return CookieHealth{State: "bad", Code: "cookie_invalid", Message: "Cookie 未登录或已失效"}
}

func QqBaseQuery(cfg Obj, key string) url.Values {
	q := url.Values{}
	q.Set("key", key)
	q.Set("format", "json")
	q.Set("g_tk", "5381")
	q.Set("inCharset", "utf8")
	q.Set("outCharset", "utf-8")
	q.Set("platform", "yqq")
	q.Set("needNewCode", "0")
	q.Set("loginUin", "0")
	q.Set("hostUin", "0")
	q.Set("notice", "0")
	return q
}

func QqSmartboxItems(cfg Obj, key string, limit int) []Candidate {
	if strings.TrimSpace(key) == "" {
		return nil
	}
	body, err := HttpGet(cfg, qqSmartbox+"?"+QqBaseQuery(cfg, key).Encode(), QqHeaders(),
		ProviderCookie(cfg, "qq"))
	if err != nil {
		diagErr(cfg, "qq", err)
		return nil
	}
	var res struct {
		Data struct {
			Song struct {
				Itemlist []struct {
					Mid    string      `json:"mid"`
					ID     json.Number `json:"id"`
					Name   string      `json:"name"`
					Singer string      `json:"singer"`
				} `json:"itemlist"`
			} `json:"song"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &res) != nil {
		return nil
	}
	var out []Candidate
	for i, it := range res.Data.Song.Itemlist {
		if i >= limit {
			break
		}
		id := it.Mid
		if id == "" {
			id = it.ID.String()
		}
		out = append(out, Candidate{Source: "QQ音乐", ID: id, Title: it.Name,
			Artist: it.Singer, HasSync: true})
	}
	return out
}

func qqLegacySearch(cfg Obj, track Obj, limit int) []Candidate {
	q := url.Values{}
	q.Set("ct", "24")
	q.Set("qqmusic_ver", "1298")
	q.Set("new_json", "1")
	q.Set("remoteplace", "txt.yqq.song")
	q.Set("t", "0")
	q.Set("aggr", "1")
	q.Set("cr", "1")
	q.Set("catZhida", "1")
	q.Set("lossless", "0")
	q.Set("flag_qc", "0")
	q.Set("p", "1")
	q.Set("n", strconv.Itoa(limit))
	q.Set("w", strings.TrimSpace(core.Str(track["title"])+" "+core.Str(track["artist"])))
	q.Set("format", "json")
	q.Set("g_tk", "5381")
	q.Set("platform", "yqq")
	q.Set("needNewCode", "0")
	q.Set("loginUin", "0")
	q.Set("hostUin", "0")
	q.Set("inCharset", "utf8")
	q.Set("outCharset", "utf-8")
	q.Set("notice", "0")
	body, err := HttpGet(cfg, qqLegacySoso+"?"+q.Encode(), QqHeaders(), ProviderCookie(cfg, "qq"))
	if err != nil {
		diagErr(cfg, "qq", err)
		return nil
	}
	var res struct {
		Data struct {
			Song struct {
				List []struct {
					SongMid   string      `json:"songmid"`
					SongID    json.Number `json:"songid"`
					SongName  string      `json:"songname"`
					AlbumName string      `json:"albumname"`
					Interval  float64     `json:"interval"`
					Singer    []struct {
						Name string `json:"name"`
					} `json:"singer"`
				} `json:"list"`
			} `json:"song"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &res) != nil {
		return nil
	}
	var out []Candidate
	for i, s := range res.Data.Song.List {
		if i >= limit {
			break
		}
		id := s.SongMid
		if id == "" {
			id = s.SongID.String()
		}
		var names []string
		for _, x := range s.Singer {
			names = append(names, x.Name)
		}
		out = append(out, Candidate{Source: "QQ音乐", ID: id, Title: s.SongName,
			Artist: strings.Join(names, "/"), Album: s.AlbumName, Duration: s.Interval, HasSync: true})
	}
	return out
}

func SearchQQ(cfg Obj, track Obj, limit int) []Candidate {
	if !ProviderOn(cfg, "qq") {
		return nil
	}
	var queries []string
	if b := strings.TrimSpace(core.Str(track["title"]) + " " + core.Str(track["artist"])); b != "" {
		queries = append(queries, b)
	}
	if t := core.Str(track["title"]); t != "" {
		queries = append(queries, t)
	}
	if a, ar := core.Str(track["album"]), core.Str(track["artist"]); a != "" && ar != "" {
		queries = append(queries, strings.TrimSpace(a+" "+ar))
	}
	for _, key := range queries {
		if out := QqSmartboxItems(cfg, key, limit); len(out) > 0 {
			return out
		}
	}
	if out := qqLegacySearch(cfg, track, limit); len(out) > 0 {
		return out
	}
	return nil
}

// ---------------- QQ 音乐 ----------------

// 这些入口是可替换变量而不是常量：单测需要把它们指到本地测试服务器，
// 以便在不联网的前提下覆盖平台解析分支（与 neteaseHosts 的做法一致）。
var (
	qqSmartbox   = "https://c.y.qq.com/splcloud/fcgi-bin/smartbox_new.fcg"
	qqLegacySoso = "https://c.y.qq.com/soso/fcgi-bin/client_search_cp"
	qqLegacyLyr  = "https://c.y.qq.com/lyric/fcgi-bin/fcg_query_lyric_new.fcg"
	qqSingleSong = "https://c.y.qq.com/v8/fcg-bin/fcg_play_single_song.fcg"
	qqMusicu     = "https://u.y.qq.com/cgi-bin/musicu.fcg"
)

func QqLyric(cfg Obj, songmid string) string {
	text, _ := QqLyricEx(cfg, songmid)
	return text
}

// QqLyricEx 把网络/解析失败与「平台没有歌词」分开返回，供自动下载区分
// 「可重试的失败」与「确实无歌词」。
func QqLyricEx(cfg Obj, songmid string) (string, error) {
	if songmid == "" {
		return "", nil
	}
	payload := map[string]interface{}{
		"comm": map[string]interface{}{"ct": 24, "cv": 0, "uin": "0"},
		"req_0": map[string]interface{}{
			"module": "music.musichallSong.PlayLyricInfo",
			"method": "GetPlayLyricInfo",
			"param":  map[string]interface{}{"songMID": songmid, "songID": 0, "lrc_t": 0, "qrc_t": 0, "trans_t": 0, "format": "lrc", "type": 1},
		},
	}
	b, _ := json.Marshal(payload)
	body, err := PostJSON(cfg, qqMusicu, b, QqHeaders(), ProviderCookie(cfg, "qq"))
	if err == nil {
		var res struct {
			Req0 struct {
				Data struct {
					Lyric string `json:"lyric"`
					Trans string `json:"trans"`
				} `json:"data"`
			} `json:"req_0"`
		}
		if json.Unmarshal(body, &res) == nil {
			lyric, trans := res.Req0.Data.Lyric, res.Req0.Data.Trans
			lyric = DecodeMaybeBase64(lyric)
			trans = DecodeMaybeBase64(trans)
			if merged := MergeTranslation(lyric, trans); merged != "" {
				return merged, nil
			}
		} else {
			err = errors.New("QQ 音乐歌词响应解析失败")
		}
	}
	q := QqBaseQuery(cfg, "")
	q.Del("key")
	q.Set("songmid", songmid)
	q.Set("nobase64", "1")
	h := QqHeaders()
	h["Referer"] = QQWebBase + "/n/ryqq/songDetail/" + songmid
	body2, err2 := HttpGet(cfg, qqLegacyLyr+"?"+q.Encode(), h, ProviderCookie(cfg, "qq"))
	if err2 != nil {
		if err != nil {
			return "", err
		}
		return "", err2
	}
	s := strings.TrimSpace(string(body2))
	s = strings.TrimPrefix(s, "MusicJsonCallback(")
	s = strings.TrimSuffix(s, ")")
	var res2 struct {
		Lyric string `json:"lyric"`
	}
	if json.Unmarshal([]byte(s), &res2) != nil {
		return "", errors.New("QQ 音乐旧接口歌词响应解析失败")
	}
	return DecodeMaybeBase64(res2.Lyric), nil
}

func DecodeMaybeBase64(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(s, "[") {
		return s
	}
	if out, err := base64.StdEncoding.DecodeString(s); err == nil {
		return string(out)
	}
	// 不是 base64 就按纯文本返回。以前解码失败返回空串，QQ 的无时间轴歌词 /
	// 译文会被静默丢掉，看起来就是“接口有返回但歌词没了”。
	return s
}

var htmlTagRe = regexp.MustCompile(`<[^>]+>`)

func PostJSON(cfg Obj, href string, body []byte, headers map[string]string, cookie string) ([]byte, error) {
	return PostJSONCtx(ctxOf(cfg), cfg, href, body, headers, cookie)
}

// postJSONCtx 与 httpGetCtx 对称：请求绑定任务的 ctx，重试退避也能被取消打断。
// 之前用 http.NewRequest + time.Sleep，取消任务后在途 POST 要等满整个客户端超时。
func PostJSONCtx(ctx context.Context, cfg Obj, href string, body []byte, headers map[string]string, cookie string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := throttleHostCtx(ctx, href); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, "POST", href, strings.NewReader(string(body)))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "MusicLibDoc/2.0 (Go)")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		retry := time.Duration(0)
		resp, err := ProviderClient(cfg).Do(req)
		if err != nil {
			lastErr = err
		} else {
			if resp.StatusCode == 429 {
				retry = retryAfterDelay(resp, time.Second)
				deferHost(href, retry)
			}
			out, readErr := io.ReadAll(io.LimitReader(resp.Body, CoverEmbedMax+1))
			resp.Body.Close() // #nosec G104 -- 只读响应体已读尽，Close 错误不影响业务结果
			if readErr != nil {
				lastErr = readErr
			} else if len(out) > CoverEmbedMax {
				lastErr = fmt.Errorf("响应体超过 %d 字节", CoverEmbedMax)
			} else if resp.StatusCode < 400 {
				return out, nil
			} else {
				lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
				if resp.StatusCode != 429 && resp.StatusCode < 500 {
					return nil, lastErr
				}
			}
		}
		if attempt == 0 {
			if retry <= 0 {
				retry = 400 * time.Millisecond
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(retry):
			}
		}
	}
	return nil, lastErr
}

// ---------------- 统一入口 ----------------

// searchAll 等价 providers.search_all：返回按得分排序、按 (source,id) 去重的候选（不含正文）。
func SearchAll(track Obj, cfg Obj, limitPer int) []Candidate {
	if limitPer <= 0 {
		limitPer = 5
	}
	var all []Candidate
	queryTracks := core.TrackSearchVariants(track)
	for _, name := range []string{"netease", "qq", "lrclib"} {
		for _, queryTrack := range queryTracks {
			var part []Candidate
			switch name {
			case "netease":
				part = SearchNetease(cfg, queryTrack, limitPer)
			case "qq":
				part = SearchQQ(cfg, queryTrack, limitPer)
			case "lrclib":
				if ProviderOn(cfg, "lrclib") {
					part = searchLRCLIB(cfg, queryTrack, limitPer)
				}
			}
			all = append(all, part...)
		}
	}
	for i := range all {
		all[i].Score = core.ScoreCandidatePy(track, &all[i])
	}
	SortCandidates(all)
	seen := map[string]bool{}
	uniq := make([]Candidate, 0, len(all))
	for _, c := range all {
		k := c.Source + "\x00" + c.ID
		if seen[k] {
			continue
		}
		seen[k] = true
		uniq = append(uniq, c)
	}
	return uniq
}

func SortCandidates(list []Candidate) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j].Score > list[j-1].Score; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}

// ensureLyric 等价 providers.fetch_lyric：候选没有正文时按源取一次。
func EnsureLyric(cfg Obj, c *Candidate) string {
	text, _ := EnsureLyricEx(cfg, c)
	return text
}

// EnsureLyricEx 取歌词并把「网络/风控失败」与「平台确实没有歌词」分开：
// 只返回 error 时才是可重试的失败，空文本 + nil 表示平台没有这份歌词。
func EnsureLyricEx(cfg Obj, c *Candidate) (string, error) {
	if c.Text != "" {
		return c.Text, nil
	}
	var err error
	switch c.Source {
	case "网易云":
		c.Text, err = neteaseLyricEx(cfg, c.ID)
	case "QQ音乐":
		var text string
		text, err = QqLyricEx(cfg, c.ID)
		c.Text = htmlTagRe.ReplaceAllString(text, "")
	}
	return c.Text, err
}

// chooseLyric 近似 1.8.38 的 choose.pick（无平台槽位时的检索择优路径）：
// 抓前 4 个候选正文 → 按「时间轴是否能铺满音频」分档，再按综合分挑。
var _ = utf8.RuneCountInString
