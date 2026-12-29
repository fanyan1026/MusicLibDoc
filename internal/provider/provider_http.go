package provider

// HTTP 收发：Client 统一传输、重试、限流与 Cookie 降级；包级函数只保留
// 兼容入口，平台文件统一通过 NewClient(cfg) 发起请求。
import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Client 绑定一份配置快照，提供平台适配层共用的 HTTP 入口。
// 它不缓存连接池（连接池由 ProviderClient 管理），只是把传输策略收口到一处。
type Client struct {
	cfg *Runtime
}

func NewClient(cfg *Runtime) Client { return Client{cfg: cfg} }

func HttpGet(cfg *Runtime, href string, headers map[string]string, cookie string) ([]byte, error) {
	return NewClient(cfg).Get(href, headers, cookie)
}

// HttpGetCtx 是带 Cookie 的 GET 入口：被鉴权类错误挡住（3xx/401/403）时，
// 换空 Cookie 再试一次，仍失败才报错。降级逻辑见 provider_cookie_fallback.go。
func HttpGetCtx(ctx context.Context, cfg *Runtime, href string, headers map[string]string, cookie string) ([]byte, error) {
	return NewClient(cfg).GetCtx(ctx, href, headers, cookie)
}

func (c Client) Get(href string, headers map[string]string, cookie string) ([]byte, error) {
	return c.GetCtx(Ctx(c.cfg), href, headers, cookie)
}

func (c Client) GetCtx(ctx context.Context, href string, headers map[string]string, cookie string) ([]byte, error) {
	body, err := c.getOnce(ctx, href, headers, cookie)
	return retryWithoutCookie(ctx, cookie, body, err, func() ([]byte, error) {
		return c.getOnce(ctx, href, headers, "")
	})
}

func (c Client) getOnce(ctx context.Context, href string, headers map[string]string, cookie string) ([]byte, error) {
	return c.requestWithRetry(ctx, http.MethodGet, href, nil, headers, cookie)
}

// requestWithRetry 是 GET/POST 共用的「两次尝试 + 429 退避」循环：
// 统一构造请求、默认请求头、Cookie 注入、限速、取消与重试；Cookie 降级在外层。
func (c Client) requestWithRetry(ctx context.Context, method, href string, body []byte, headers map[string]string, cookie string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := throttleHostCtx(ctx, href); err != nil {
			return nil, err
		}
		var reader io.Reader
		if body != nil {
			reader = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, href, reader)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "MusicLibDoc/2.0 (Go)")
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/json")
		} else {
			req.Header.Set("Accept", "application/json, text/plain, */*")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		out, retry, err, fatal := doOnce(ctx, noRedirectClient(c.cfg), req, href)
		if fatal {
			return out, err
		}
		lastErr = err
		if attempt == 0 {
			if err := waitRetry(ctx, retry); err != nil {
				return nil, err
			}
		}
	}
	return nil, lastErr
}

// noRedirectClient 浅拷贝同一个 client（共享 Transport，不会新建连接池），只把重定向
// 改成「原样返回」：入口 302 到登录页时能拿到 3xx 本身，进而触发空 Cookie 重试。
func noRedirectClient(cfg *Runtime) *http.Client {
	cl := *ProviderClient(cfg)
	cl.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &cl
}

// waitRetry 在两次尝试之间退避。等待必须放在「收到响应」之外：连不上/代理断开时也要等，
// 否则两次请求会紧挨着打出去，反而更容易触发限流。
func waitRetry(ctx context.Context, retry time.Duration) error {
	if retry <= 0 {
		retry = 400 * time.Millisecond
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(retry):
		return nil
	}
}

// doOnce 发一次请求并把响应翻成「成功 / 可重试 / 直接失败」。
// 返回的 fatal=true 表示调用方应当立刻返回（err 已是给上层的错误）。
func doOnce(ctx context.Context, cl *http.Client, req *http.Request, href string) ([]byte, time.Duration, error, bool) {
	resp, err := cl.Do(req)
	if err != nil {
		return nil, 0, err, false
	}
	var retry time.Duration
	if resp.StatusCode == 429 {
		retry = retryAfterDelay(resp, time.Second)
		deferHost(href, retry)
		countHTTP(ctx, "rate")
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, CoverEmbedMax+1))
	resp.Body.Close() // #nosec G104 -- 只读响应体已读尽，Close 错误不影响业务结果
	switch {
	case readErr != nil:
		return nil, retry, readErr, false
	case len(body) > CoverEmbedMax:
		return nil, retry, fmt.Errorf("响应体超过 %d 字节", CoverEmbedMax), false
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		// 3xx 不能当成功：入口 302 登录页时上层只会看到「JSON 解析失败」。
		return nil, retry, redirectErr(ctx, resp.StatusCode, strings.TrimSpace(resp.Header.Get("Location"))), true
	case resp.StatusCode < 300:
		return body, retry, nil, true
	}
	err = fmt.Errorf("HTTP %d", resp.StatusCode)
	if resp.StatusCode != 429 && resp.StatusCode < 500 {
		if resp.StatusCode == 401 || resp.StatusCode == 403 {
			return nil, retry, deniedErr(ctx, resp.StatusCode), true
		}
		return nil, retry, err, true
	}
	return nil, retry, err, false
}

func PostJSON(cfg *Runtime, href string, body []byte, headers map[string]string, cookie string) ([]byte, error) {
	return NewClient(cfg).PostJSON(href, body, headers, cookie)
}

// PostJSONCtx 是带 Cookie 的 POST 入口，Cookie 降级规则与 GET 一致。
func PostJSONCtx(ctx context.Context, cfg *Runtime, href string, body []byte, headers map[string]string, cookie string) ([]byte, error) {
	return NewClient(cfg).PostJSONCtx(ctx, href, body, headers, cookie)
}

func (c Client) PostJSON(href string, body []byte, headers map[string]string, cookie string) ([]byte, error) {
	return c.PostJSONCtx(Ctx(c.cfg), href, body, headers, cookie)
}

func (c Client) PostJSONCtx(ctx context.Context, href string, body []byte, headers map[string]string, cookie string) ([]byte, error) {
	out, err := c.postJSONOnce(ctx, href, body, headers, cookie)
	return retryWithoutCookie(ctx, cookie, out, err, func() ([]byte, error) {
		return c.postJSONOnce(ctx, href, body, headers, "")
	})
}

// postJSONOnce 与 getOnce 对称：请求绑定任务的 ctx，重试退避也能被取消打断。
func (c Client) postJSONOnce(ctx context.Context, href string, body []byte, headers map[string]string, cookie string) ([]byte, error) {
	return c.requestWithRetry(ctx, http.MethodPost, href, body, headers, cookie)
}

// GetFirstOK 依序试多个同源不同 CDN 的地址（NAS 到某个域名握手卡住时自动换下一个）。
func GetFirstOK(cfg *Runtime, hosts []string, headers map[string]string, cookie string) ([]byte, error) {
	return NewClient(cfg).GetFirstOK(hosts, headers, cookie)
}

func (c Client) GetFirstOK(hosts []string, headers map[string]string, cookie string) ([]byte, error) {
	return c.GetFirstOKCtx(Ctx(c.cfg), hosts, headers, cookie)
}

// GetFirstOKCtx 每个候选请求都绑定任务的 ctx；任务取消后不再继续试下一个域名。
func (c Client) GetFirstOKCtx(ctx context.Context, hosts []string, headers map[string]string, cookie string) ([]byte, error) {
	var err error
	for _, h := range hosts {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		var body []byte
		body, err = c.GetCtx(ctx, h, headers, cookie)
		if err == nil {
			return body, nil
		}
	}
	if err == nil {
		err = fmt.Errorf("no host")
	}
	return nil, err
}

// getFirstOKCtx 保留给包内兼容测试与旧调用点。
func getFirstOKCtx(ctx context.Context, cfg *Runtime, hosts []string, headers map[string]string, cookie string) ([]byte, error) {
	return NewClient(cfg).GetFirstOKCtx(ctx, hosts, headers, cookie)
}
