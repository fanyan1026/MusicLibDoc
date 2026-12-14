package provider

// HTTP 收发：GET/POST 两条重试路径、首可用主机兜底。
import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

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
