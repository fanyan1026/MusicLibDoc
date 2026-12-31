package provider

// 平台共享设施：拨号与传输、按主机限流、客户端池、任务取消上下文、开关与 Cookie 读取。
// 各平台文件只描述自己的接口，不要在这里以外的地方另起一套限流或客户端池。
import (
	"context"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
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

// isDialIPv4Transport 判断 Transport 是否处于「直连优先 IPv4」模式。
// cover.go 为防 DNS rebinding 替换 DialContext 时须保留这个偏好，
// 否则用户勾选的优先 IPv4 会被静默丢掉。
func isDialIPv4Transport(tr *http.Transport) bool {
	if tr == nil || tr.DialContext == nil {
		return false
	}
	return reflect.ValueOf(tr.DialContext).Pointer() == reflect.ValueOf(dialIPv4).Pointer()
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

// 任务上下文与配置读取见 provider_runtime.go。
