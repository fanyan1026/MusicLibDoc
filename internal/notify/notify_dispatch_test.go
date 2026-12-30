package notify

// 任务通知与自动入库通知的「发不发、发到哪」：SendJobNotification /
// SendIngestNotification / SendEmail / SendWecom 此前 0%。这些函数都不在
// 接口主链路上，失败只会写一行日志，所以最容易悄悄坏掉——用户以为配好了
// 通知，实际一条也收不到。这里用本地 HTTP 校验与「端口 1 直接拒绝」的
// 方式覆盖它们的守卫分支，不真的出网。

import (
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func notifyEnv(t *testing.T) {
	t.Helper()
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
}

func withConfig(t *testing.T, cfg map[string]any) {
	t.Helper()
	// 直接保存最小配置前先加载默认配置合并，避免把 config.json 写成空对象
	// （空对象现在按损坏配置保护），同时保留用例只覆盖指定字段的语义。
	base := store.LoadConfig()
	for k, v := range cfg {
		base[k] = v
	}
	if err := store.SaveConfig(base); err != nil {
		t.Fatal(err)
	}
}

// captureLogf 接住异步 goroutine 的日志，用于断言「失败了也留痕」。
func captureLogf(t *testing.T) chan string {
	t.Helper()
	ch := make(chan string, 8)
	old := logf
	logf = func(level, msg string) {
		select {
		case ch <- level + " " + msg:
		default:
		}
	}
	t.Cleanup(func() { logf = old })
	return ch
}

func waitLog(t *testing.T, ch chan string, contains string) string {
	t.Helper()
	deadline := time.After(8 * time.Second)
	for {
		select {
		case line := <-ch:
			if contains == "" || (len(line) > 0 && containsSub(line, contains)) {
				return line
			}
		case <-deadline:
			t.Fatalf("等待日志 %q 超时", contains)
		}
	}
}

func containsSub(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestSendJobNotificationGuards(t *testing.T) {
	notifyEnv(t)
	ch := captureLogf(t)

	// nil 快照：直接返回，不能 panic
	SendJobNotification(nil)

	// 没配 notify 段：返回
	withConfig(t, map[string]any{})
	SendJobNotification(&JobNotice{Status: "done", Kind: "fix", Summary: JobSummary{Fixed: 3}})

	// 网关拦截：dry_run / 无结果 / error 但没勾「出错通知」
	// 注意默认配置里 on_error=true（创建配置时就带默认值），所以这里必须显式关掉
	n := map[string]any{"email_enabled": true, "email_host": "127.0.0.1", "email_port": 1, "email_from": "a@b.c", "email_to": "x@y.z", "on_error": false}
	withConfig(t, map[string]any{"notify": n})
	SendJobNotification(&JobNotice{Status: "done", Kind: "fix", Summary: JobSummary{Fixed: 1, DryRun: true}})
	SendJobNotification(&JobNotice{Status: "done", Kind: "fix"})
	SendJobNotification(&JobNotice{Status: "error", Kind: "fix"})
	// 上面三次都不该产生日志（网关拦住，连 goroutine 都没起）
	select {
	case line := <-ch:
		t.Fatalf("被网关拦住的快照不该发通知：%s", line)
	case <-time.After(150 * time.Millisecond):
	}

	// 真发：邮件通道配置不可达（端口 1 会立刻拒绝），必须留一条 WARN 而不是静默
	SendJobNotification(&JobNotice{Status: "done", Kind: "fix", Title: "修复", Summary: JobSummary{Fixed: 5}})
	line := waitLog(t, ch, "Email notification failed")
	if !containsSub(line, "WARN") {
		t.Fatalf("邮件失败应以 WARN 记录，实际 %q", line)
	}

	// 企业微信通道：webhook 不是官方地址时同样要留痕
	n2 := map[string]any{"wecom_enabled": true, "wecom_webhook": "http://example.com/hook?key=k"}
	withConfig(t, map[string]any{"notify": n2})
	SendJobNotification(&JobNotice{Status: "done", Kind: "fix", Title: "修复", Summary: JobSummary{Fixed: 5}})
	line = waitLog(t, ch, "WeCom notification failed")
	if !containsSub(line, "官方 HTTPS") {
		t.Fatalf("应说明 webhook 必须是官方地址，实际 %q", line)
	}
}

func TestSendIngestNotificationGuards(t *testing.T) {
	notifyEnv(t)
	ch := captureLogf(t)

	// 一条都没处理：不发
	withConfig(t, map[string]any{"notify": map[string]any{"on_ingest": true, "email_enabled": true}})
	SendIngestNotification(0, 0, "")

	// 没勾「入库通知」：不发
	withConfig(t, map[string]any{"notify": map[string]any{"on_ingest": false, "email_enabled": true}})
	SendIngestNotification(3, 1, "坏文件")

	// 勾了但没配邮件：SendEmail 报「未配置完整」，留痕
	withConfig(t, map[string]any{"notify": map[string]any{"on_ingest": true, "email_enabled": true}})
	SendIngestNotification(3, 1, "坏文件")
	waitLog(t, ch, "Email notification failed")
}

func TestSendEmailGuards(t *testing.T) {
	// 缺 host/to：明确报配置不完整，不能尝试连接
	cfg := map[string]any{"notify": map[string]any{"email_host": "", "email_from": "a@b.c", "email_to": "x@y.z"}}
	if err := SendEmail(configFromMap(cfg), "s", "b"); err == nil {
		t.Fatal("缺 host 应报错")
	}
	cfg = map[string]any{"notify": map[string]any{"email_host": "127.0.0.1", "email_port": 1, "email_from": "a@b.c", "email_to": ""}}
	if err := SendEmail(configFromMap(cfg), "s", "b"); err == nil {
		t.Fatal("缺收件人应报错")
	}
	// 连不上：返回底层错误（端口 1 立刻拒绝）
	cfg = map[string]any{"notify": map[string]any{"email_host": "127.0.0.1", "email_port": 1, "email_from": "a@b.c", "email_to": "x@y.z", "email_tls": false}}
	if err := SendEmail(configFromMap(cfg), "s", "b"); err == nil {
		t.Fatal("连接被拒绝应返回错误")
	}
}

func TestSendWecomGuards(t *testing.T) {
	if err := SendWecom(configFromMap(map[string]any{}), "x"); err == nil {
		t.Fatal("未配置 webhook 应报错")
	}
	cfg := map[string]any{"notify": map[string]any{"wecom_webhook": "http://127.0.0.1/hook?key=k"}}
	if err := SendWecom(configFromMap(cfg), "x"); err == nil || !containsSub(err.Error(), "官方 HTTPS") {
		t.Fatalf("非官方地址应拒绝，实际 %v", err)
	}
}

func TestWecomHTTPClientConfig(t *testing.T) {
	c := WecomHTTPClient(configFromMap(map[string]any{}).Net)
	if c == nil || c.Transport == nil {
		t.Fatal("默认应返回带自定义 Transport 的客户端")
	}
	// 重定向必须禁用：webhook 被 302 到别处时不能把内容发过去
	if err := c.CheckRedirect(nil, nil); err != http.ErrUseLastResponse {
		t.Fatalf("必须禁止跟随重定向，实际 %v", err)
	}

	// 配置了代理与 IPv4 偏好也要能建出来
	cfg := map[string]any{"net": map[string]any{"proxy": "127.0.0.1:8080", "prefer_ipv4": false}}
	c2 := WecomHTTPClient(configFromMap(cfg).Net)
	if c2 == nil {
		t.Fatal("带代理配置也应返回客户端")
	}
	// 裸 host:port 必须被当成非法 URL（没有 scheme），代理才会走补 scheme 的分支。
	bare := "127.0.0.1:8080"
	//lint:ignore SA1007 就是要验证「裸 host:port 不能被当成合法 URL」这条前置条件
	if u, err := url.Parse(bare); err == nil && u.Host == "" {
		t.Fatal("前置断言：裸 host:port 需要补 scheme")
	}
}
