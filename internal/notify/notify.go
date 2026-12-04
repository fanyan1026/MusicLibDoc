package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// Logf 由 bootstrap 注入，notify 包不直接依赖 main 的日志实现。
var Logf = func(level, msg string) {}

// SendJobNotification 只发任务级摘要，不逐首刷屏；邮件和企业微信都异步发出。
func SendJobNotification(snap core.Obj) {
	if snap == nil {
		return
	}
	cfg := store.LoadConfig()
	n, _ := cfg["notify"].(core.Obj)
	if n == nil {
		return
	}
	status := core.Str(snap["status"])
	kind := core.Str(snap["kind"])
	title := core.Str(snap["title"])
	sum, _ := snap["summary"].(core.Obj)
	if sum == nil {
		sum = core.Obj{}
	}
	if !NotifyGate(n, status, kind, sum) {
		return
	}
	got := int(core.NumOr(sum["downloaded"], 0))
	axis := int(core.NumOr(sum["axis_downloaded"], 0))
	fixed := int(core.NumOr(sum["fixed"], 0))
	formatted := int(core.NumOr(sum["formatted"], 0))
	tagged := int(core.NumOr(sum["tagged"], 0))
	covers := int(core.NumOr(sum["covers"], 0))
	resolved := int(core.NumOr(sum["album_resolved"], 0))
	lines := []string{
		fmt.Sprintf("状态：%s", map[string]string{"done": "完成", "error": "失败", "cancelled": "已取消"}[status]),
		fmt.Sprintf("范围：%s", core.Str(sum["scope"])),
	}
	if got > 0 || axis > 0 {
		lines = append(lines, fmt.Sprintf("新补歌词：%d 首（其中补时间轴 %d 首）", got, axis))
	}
	if fixed > 0 {
		lines = append(lines, fmt.Sprintf("本地修复：%d 首", fixed))
	}
	if formatted > 0 {
		lines = append(lines, fmt.Sprintf("格式统一：%d 首", formatted))
	}
	if tagged > 0 || covers > 0 {
		lines = append(lines, fmt.Sprintf("标签：%d 首；封面：%d 首", tagged, covers))
	}
	if resolved > 0 {
		lines = append(lines, fmt.Sprintf("专辑匹配：%d 张成功，%d 张未匹配", resolved, int(core.NumOr(sum["album_failed"], 0))))
	}
	if e := core.Str(sum["error"]); e != "" {
		lines = append(lines, "失败原因："+e)
	}
	body := "【乐库医生】" + title + "\n" + strings.Join(lines, "\n")
	subject := "【乐库医生】" + title + " · " + map[string]string{"done": "完成", "error": "失败", "cancelled": "已取消"}[status]
	go func() {
		if core.Truthy(n["email_enabled"]) {
			if err := SendEmail(cfg, subject, body); err != nil {
				Logf("WARN", "邮件通知失败："+err.Error())
			}
		}
		if core.Truthy(n["wecom_enabled"]) {
			if err := SendWecom(cfg, body); err != nil {
				Logf("WARN", "企业微信通知失败："+err.Error())
			}
		}
	}()
}

// NotifyGate 判断一次任务是否值得发通知（纯逻辑，便于回归测试）。
// 失败任务单独走 on_error；专辑匹配成功也计入「有结果」。
func NotifyGate(n core.Obj, status, kind string, sum core.Obj) bool {
	if b, _ := sum["dry_run"].(bool); b {
		return false
	}
	// 即使下载/自动任务的日常开关没开，只要勾了"出错时通知"，失败也要发出去，
	// 否则 on_download / on_auto 会把 on_error 吞掉。
	errorWanted := status == "error" && core.Truthy(n["on_error"])
	if status == "error" && !errorWanted {
		return false
	}
	if kind == "download" && !core.Truthy(n["on_download"]) && !errorWanted {
		return false
	}
	if kind == "auto" && !core.Truthy(n["on_auto"]) && !errorWanted {
		return false
	}
	total := 0
	for _, k := range []string{"downloaded", "axis_downloaded", "fixed", "formatted", "tagged", "covers", "album_resolved"} {
		total += int(core.NumOr(sum[k], 0))
	}
	if status == "done" && total == 0 {
		return false
	}
	return true
}

func HeaderSafe(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
}

func MailAddress(s string) string {
	// 设置页允许写「乐库医生 <mail@example.com>」，但 SMTP 信封只接受裸地址。
	if a, err := mail.ParseAddress(strings.TrimSpace(s)); err == nil {
		return a.Address
	}
	return strings.TrimSpace(s)
}

func SendEmail(cfg core.Obj, subject, body string) error {
	n, _ := cfg["notify"].(core.Obj)
	host := core.Str(n["email_host"])
	port := int(core.NumOr(n["email_port"], 465))
	user := core.Str(n["email_user"])
	pass := core.Str(n["email_pass"])
	from := core.Str(n["email_from"])
	if from == "" {
		from = user
	}
	from = HeaderSafe(from)
	to := SplitNotifyList(core.Str(n["email_to"]))
	for i := range to {
		to[i] = HeaderSafe(to[i])
	}
	subject = HeaderSafe(subject)
	if host == "" || MailAddress(from) == "" || len(to) == 0 {
		return fmt.Errorf("邮件通知未配置完整（host/from/to）")
	}
	tlsOn := true
	if b, ok := n["email_tls"].(bool); ok {
		tlsOn = b
	}
	addr := net.JoinHostPort(host, fmt.Sprintf("%d", port))
	var conn net.Conn
	var err error
	conf := &tls.Config{ServerName: host}
	if tlsOn && port == 465 {
		// tls.Dial 不带连接超时，服务器不响应时可能永久挂住；改用带 Dialer 的变体。
		conn, err = tls.DialWithDialer(&net.Dialer{Timeout: 15 * time.Second}, "tcp", addr, conf)
	} else {
		conn, err = net.DialTimeout("tcp", addr, 15*time.Second)
	}
	if err != nil {
		return err
	}
	defer conn.Close()
	// 整个 SMTP 会话设总超时：连接建好后服务器若在 AUTH / DATA 阶段不回应，
	// 也不能让通知 goroutine 或 /api/notify/test 一直挂住。
	_ = conn.SetDeadline(time.Now().Add(45 * time.Second))
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	defer c.Quit()
	if tlsOn && port != 465 {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return fmt.Errorf("SMTP 服务器不支持 STARTTLS，已停止发送")
		}
		if err := c.StartTLS(conf); err != nil {
			return err
		}
	}
	if user != "" {
		if ok, _ := c.Extension("AUTH"); !ok {
			return fmt.Errorf("SMTP 服务器不支持 AUTH，已停止发送")
		}
		if err := c.Auth(smtp.PlainAuth("", user, pass, host)); err != nil {
			return err
		}
	}
	if err := c.Mail(MailAddress(from)); err != nil {
		return err
	}
	for _, rcpt := range to {
		if err := c.Rcpt(MailAddress(rcpt)); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	msgID := RandomHex(8)
	hdr := []string{
		"From: " + from,
		"To: " + strings.Join(to, ", "),
		"Subject: " + mime.QEncoding.Encode("UTF-8", subject),
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=UTF-8",
		"Content-Transfer-Encoding: 8bit",
		"Date: " + time.Now().Format(time.RFC1123Z),
		"Message-ID: <" + msgID + "@MusicLibDoc>",
		"",
		body,
	}
	if _, err := w.Write([]byte(strings.Join(hdr, "\r\n"))); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return nil
}

func ValidatedWecomURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !strings.EqualFold(u.Scheme, "https") ||
		!strings.EqualFold(u.Hostname(), "qyapi.weixin.qq.com") ||
		(u.Port() != "" && u.Port() != "443") || u.EscapedPath() != "/cgi-bin/webhook/send" ||
		u.User != nil || u.Fragment != "" || u.Query().Get("key") == "" {
		return nil, fmt.Errorf("企业微信 webhook 必须是官方 HTTPS 地址（qyapi.weixin.qq.com）")
	}
	return u, nil
}

func SanitizeWecomError(err error, u *url.URL) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if u != nil {
		if key := u.Query().Get("key"); key != "" {
			msg = strings.ReplaceAll(msg, key, "***")
			msg = strings.ReplaceAll(msg, url.QueryEscape(key), "***")
		}
		if u.User != nil {
			msg = strings.ReplaceAll(msg, u.User.String(), "***")
			msg = strings.ReplaceAll(msg, u.User.Username(), "***")
			if pass, ok := u.User.Password(); ok && pass != "" {
				msg = strings.ReplaceAll(msg, pass, "***")
			}
		}
	}
	return errors.New(msg)
}

func WecomHTTPClient(cfg core.Obj) *http.Client {
	preferIPv4 := true
	proxy := ""
	if n, ok := cfg["net"].(core.Obj); ok {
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
	return &http.Client{
		Transport: provider.ProviderTransport(preferIPv4, proxyURL),
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func ParseWecomResponse(body []byte) error {
	var r struct {
		ErrCode *int   `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if err := json.Unmarshal(body, &r); err != nil || r.ErrCode == nil {
		return fmt.Errorf("企业微信返回了无效 JSON 或缺少 errcode")
	}
	if *r.ErrCode != 0 {
		return fmt.Errorf("企业微信返回 errcode=%d %s", *r.ErrCode, r.ErrMsg)
	}
	return nil
}

func SendWecom(cfg core.Obj, content string) error {
	n, _ := cfg["notify"].(core.Obj)
	hook := core.Str(n["wecom_webhook"])
	if hook == "" {
		return fmt.Errorf("企业微信 webhook 未配置")
	}
	u, err := ValidatedWecomURL(hook)
	if err != nil {
		return err
	}
	if len([]rune(content)) > 3500 {
		content = string([]rune(content)[:3500]) + "…"
	}
	payload := core.Obj{"msgtype": "text", "text": core.Obj{"content": content}}
	b, _ := json.Marshal(payload)
	// 通知测试是同步请求，webhook 卡住时不能让接口永久挂起。
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(b))
	if err != nil {
		return SanitizeWecomError(err, u)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "MusicLibDoc/"+core.Version)
	client := WecomHTTPClient(cfg)
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		return SanitizeWecomError(err, u)
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close() // #nosec G104 -- 响应体已读尽，Close 错误不影响通知结果
	if readErr != nil {
		return SanitizeWecomError(readErr, u)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("企业微信返回 HTTP %d（已禁止重定向）", resp.StatusCode)
	}
	return SanitizeWecomError(ParseWecomResponse(body), u)
}

func SendNotifyTest(cfg core.Obj, channel string) core.Obj {
	n, _ := cfg["notify"].(core.Obj)
	channel = strings.ToLower(strings.TrimSpace(channel))
	// 明确指定通道时，即使开关没勾也照样测试，方便先验证配置再启用。
	testEmail := channel == "email" || (channel == "" && core.Truthy(n["email_enabled"]))
	testWecom := channel == "wecom" || (channel == "" && core.Truthy(n["wecom_enabled"]))
	out := core.Obj{}
	body := "【乐库医生】这是一条通知测试消息。\n如果你收到，说明通知配置已经生效。"
	if testEmail {
		if err := SendEmail(cfg, "【乐库医生】通知测试", body); err != nil {
			out["email"] = "失败：" + err.Error()
		} else {
			out["email"] = "已发送"
		}
	} else if channel == "" {
		out["email"] = "未启用"
	}
	if testWecom {
		if err := SendWecom(cfg, body); err != nil {
			out["wecom"] = "失败：" + err.Error()
		} else {
			out["wecom"] = "已发送"
		}
	} else if channel == "" {
		out["wecom"] = "未启用"
	}
	return out
}

func SplitNotifyList(s string) []string {
	var out []string
	for _, x := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == ' ' }) {
		x = strings.TrimSpace(x)
		if x != "" {
			out = append(out, x)
		}
	}
	return out
}

func RandomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
