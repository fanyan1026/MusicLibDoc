package provider

// 平台共享设施：拨号与传输、按主机限流、客户端池、任务取消上下文、开关与 Cookie 读取。
// 各平台文件只描述自己的接口，不要在这里以外的地方另起一套限流或客户端池。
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
	if err != nil {
		return nil
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	hostMu.Lock()
	now := time.Now()
	prev := hostLast[host]
	interval := hostMinInterval(host)
	wait := interval - now.Sub(prev)
	reserved := now
	if wait > 0 {
		reserved = now.Add(wait)
	}
	hostLast[host] = reserved
	hostMu.Unlock()
	if wait <= 0 {
		return nil
	}
	select {
	case <-ctx.Done():
		// 只回滚自己预定的槽位；若期间已有后续请求占了更晚的槽位，不能覆盖它。
		hostMu.Lock()
		if hostLast[host].Equal(reserved) {
			if prev.IsZero() {
				delete(hostLast, host)
			} else {
				hostLast[host] = prev
			}
		}
		hostMu.Unlock()
		return ctx.Err()
	case <-time.After(wait):
		return nil
	}
}

// deferHost 把某主机的下一次可用时间往后推，用于 429 的 Retry-After：
// 只让当前请求退避是不够的，同一批任务里的下一个请求要一起等。
func deferHost(href string, d time.Duration) {
	u, err := url.Parse(href)
	if err != nil || d <= 0 {
		return
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return
	}
	until := time.Now().Add(d)
	hostMu.Lock()
	if until.After(hostLast[host]) {
		hostLast[host] = until
	}
	hostMu.Unlock()
}

// isPlainLyricText 过滤“恰好是 4 的倍数长度、全由 base64 字母组成”的纯文本
// （如 "Love"），它的解码结果通常不是有效 UTF-8 或夹着控制字符。
func isPlainLyricText(b []byte) bool {
	if !utf8.Valid(b) {
		return false
	}
	for _, r := range string(b) {
		if r == '\n' || r == '\r' || r == '\t' {
			continue
		}
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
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
const ClientCacheMax = 8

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
	for len(clientCache) >= ClientCacheMax && len(clientOrder) > 0 {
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

// ctxOf 从 cfg 取回任务上下文；未绑定任务时等价于 context.Background()。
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

// SearchBudget 是单次曲目检索的总预算。网易这类源一次检索会叠「两档接口 ×
// 三个 CDN × 两轮标题变体」，每层各自重试 2 次、每次 8 秒，风控/网络抖动时
// 单曲能把任务槽占住几分钟。这里在任务上下文上再叠一层总时限：超时后同一源
// 剩下的请求全部立刻返回（任务取消仍然可以更早打断）。
const SearchBudget = 20 * time.Second

// WithSearchBudget 返回带「任务 ctx + 检索预算」的 cfg 浅克隆以及清理函数。
// 用法：scfg, done := WithSearchBudget(cfg); defer done()。
func WithSearchBudget(cfg Obj) (Obj, func()) {
	ctx, cancel := context.WithTimeout(ctxOf(cfg), SearchBudget)
	key := fmt.Sprintf("ctx-%d-%d", atomic.AddUint64(&requestCtxSeq, 1), time.Now().UnixNano())
	requestCtxs.Store(key, ctx)
	cp := make(Obj, len(cfg)+1)
	for k, v := range cfg {
		cp[k] = v
	}
	cp[requestCtxKey] = key
	return cp, func() {
		requestCtxs.Delete(key)
		cancel()
	}
}

func ContextErr(cfg Obj) error {
	return ctxOf(cfg).Err()
}

// Ctx 返回 cfg 绑定的任务上下文；没有绑定任务时等价于 context.Background()。
// 需要在已有 ctx 上再叠总预算的调用方（如专辑详情多入口抓取）用它派生，
// 这样取消任务能直接打断剩余入口，而不是把 20 秒预算走完。
func Ctx(cfg Obj) context.Context { return ctxOf(cfg) }

var providerOptInNames = map[string]bool{}

func init() {
	// 注册表在包初始化时构建；这里用 init 汇总 OptIn 标记，避免 ProviderOn
	// 的初始化依赖反向引用 sources 形成初始化环。
	for _, s := range sources {
		if s.OptIn {
			providerOptInNames[s.Name] = true
		}
	}
}

func sourceOptIn(name string) bool {
	return providerOptInNames[name]
}

// ProviderOn 决定平台是否启用。新平台（OptIn）缺键即关，其它平台缺键即开；
// 显式 false 一律关闭，lrclib.enabled 的旧开关仍覆盖 providers.lrclib。
func ProviderOn(cfg Obj, name string) bool {
	optIn := sourceOptIn(name)
	p, ok := cfg["providers"].(Obj)
	if !ok {
		// 没有 providers 配置对象时按空对象处理：新平台缺键即关，老平台留 true。
		if !optIn {
			return true
		}
		return false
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
		return !optIn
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
