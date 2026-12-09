package provider

// MusicBrainz 约 1 次/秒限速与 429 Retry-After 的单元测试。

import (
	"net/http"
	"testing"
	"time"
)

func TestHostMinIntervalPerHost(t *testing.T) {
	if got := hostMinInterval("musicbrainz.org"); got != 1100*time.Millisecond {
		t.Fatalf("MusicBrainz 间隔 = %v，想要 1.1s", got)
	}
	if got := hostMinInterval("MUSICBRAINZ.ORG"); got != 1100*time.Millisecond {
		t.Fatalf("主机名比较应不区分大小写：%v", got)
	}
	if got := hostMinInterval("music.163.com"); got != 300*time.Millisecond {
		t.Fatalf("普通平台间隔 = %v，想要 300ms", got)
	}
}

func TestRetryAfterDelay(t *testing.T) {
	resp := &http.Response{Header: http.Header{}}
	resp.Header.Set("Retry-After", "3")
	if got := retryAfterDelay(resp, time.Second); got != 3*time.Second {
		t.Fatalf("秒数 Retry-After = %v，想要 3s", got)
	}

	resp.Header.Set("Retry-After", "9999")
	if got := retryAfterDelay(resp, time.Second); got != 60*time.Second {
		t.Fatalf("离谱的 Retry-After 应封顶 60s，实际 %v", got)
	}

	resp.Header.Set("Retry-After", time.Now().Add(5*time.Second).UTC().Format(http.TimeFormat))
	if got := retryAfterDelay(resp, time.Second); got < 3*time.Second || got > 5*time.Second {
		t.Fatalf("HTTP 日期 Retry-After = %v，想要约 5s", got)
	}

	resp.Header.Del("Retry-After")
	if got := retryAfterDelay(resp, time.Second); got != time.Second {
		t.Fatalf("没有 Retry-After 应使用默认 1s，实际 %v", got)
	}
}

func TestDeferHostPushesNextSlot(t *testing.T) {
	href := "https://musicbrainz.org/ws/2/artist/?query=x"
	hostMu.Lock()
	hostLast = map[string]time.Time{}
	hostMu.Unlock()

	deferHost(href, 2*time.Second)
	hostMu.Lock()
	until := hostLast["musicbrainz.org"]
	hostMu.Unlock()
	if time.Until(until) < time.Second {
		t.Fatalf("429 之后同一主机的下一个请求应一起退避，剩余 %v", time.Until(until))
	}
}
