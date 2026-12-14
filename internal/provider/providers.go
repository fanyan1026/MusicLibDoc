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
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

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
	QQWebBase         = "https://y.qq.com"
	MusicBrainzWSBase = "https://musicbrainz.org/ws/2"

	// 项目自身地址，以及 GitHub Release 更新检查入口。
	ProjectURL             = "https://github.com/fanyan1026/MusicLibDoc"
	GitHubReleaseLatestURL = "https://api.github.com/repos/fanyan1026/MusicLibDoc/releases/latest"
)

// 下列入口是变量而非常量：单测需要把它们指到本地测试服务器，
// 才能在不联网的前提下覆盖平台解析分支（与 neteaseHosts 的做法一致）。
var (
	NeteaseWebBase = "https://music.163.com"
	QQAlbumInfoURL = "https://c.y.qq.com/v8/fcg-bin/fcg_v8_album_info_cp.fcg"
	LRCLIBAPIBase  = "https://lrclib.net/api/"
)

// NeteaseHosts 是网易云的候选入口。导出为变量而不是私有常量，是为了让
// 上层包（如 albummeta）的单测也能把它指到本地测试服务器，验证解析分支。
var NeteaseHosts = []string{NeteaseWebBase, "https://interface.music.163.com",
	"https://interface3.music.163.com"}

// ---------------- LRCLIB ----------------

// ---------------- 网易云 ----------------

// neteaseCookieHealth 检查网易云 Cookie 的登录态。
// CookieHealth 是一份 Cookie 登录态体检结果。Message 是中文兜底，
// Code/Params 供前端按 @api/<code> 本地化（昵称、ID 等动态值只放 Params）。
type CookieHealth struct {
	State   string
	Code    string
	Params  Obj
	Message string
}

// ---------------- QQ 音乐 ----------------

// ---------------- 统一入口 ----------------

// chooseLyric 近似 1.8.38 的 choose.pick（无平台槽位时的检索择优路径）：
// 抓前 4 个候选正文 → 按「时间轴是否能铺满音频」分档，再按综合分挑。
var _ = utf8.RuneCountInString
