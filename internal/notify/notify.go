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
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// Logf 由 bootstrap 注入，notify 包不直接依赖 main 的日志实现。
var Logf = func(level, msg string) {}

// 通知发送的超时：SMTP 建连、整段 SMTP 会话、HTTP webhook 各自分开。
const (
	smtpDialTimeout    = 15 * time.Second
	smtpSessionTimeout = 45 * time.Second
	notifyHTTPTimeout  = 20 * time.Second
)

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
	body := JobBody(title, status, sum)
	subject := "【乐库医生】" + title + " · " + map[string]string{"done": "完成", "error": "失败", "cancelled": "已取消"}[status]
	go func() {
		// 通知是旁路：SMTP/企微内部 panic 不能带崩整个进程。
		defer store.RecoverLog("任务通知发送", nil)
		if core.Truthy(n["email_enabled"]) {
			if err := SendEmail(cfg, subject, body); err != nil {
				Logf("WARN", "Email notification failed: "+err.Error())
			}
		}
		if core.Truthy(n["wecom_enabled"]) {
			if err := SendWecom(cfg, body); err != nil {
				Logf("WARN", "WeCom notification failed: "+err.Error())
			}
		}
	}()
}

// SendIngestNotification 自动入库每轮有结果时发一条任务级摘要，
// 与自动刮削的通知风格一致，不逐首刷屏。
func SendIngestNotification(placed, failed int, firstReason string) {
	if placed == 0 && failed == 0 {
		return
	}
	cfg := store.LoadConfig()
	n, _ := cfg["notify"].(core.Obj)
	if n == nil || !core.Truthy(n["on_ingest"]) {
		return
	}
	body := IngestBody(placed, failed, firstReason)
	status := "完成"
	if placed == 0 && failed > 0 {
		status = "失败"
	}
	subject := "【乐库医生】自动入库 · " + status
	go func() {
		defer store.RecoverLog("入库通知发送", nil)
		if core.Truthy(n["email_enabled"]) {
			if err := SendEmail(cfg, subject, body); err != nil {
				Logf("WARN", "Email notification failed: "+err.Error())
			}
		}
		if core.Truthy(n["wecom_enabled"]) {
			if err := SendWecom(cfg, body); err != nil {
				Logf("WARN", "WeCom notification failed: "+err.Error())
			}
		}
	}()
}

// IngestBody 组装自动入库通知正文（纯函数，便于回归测试）。
func IngestBody(placed, failed int, firstReason string) string {
	lines := []string{
		"范围：待整理目录",
		fmt.Sprintf("已入库：%d 首", placed),
	}
	if failed > 0 {
		lines = append(lines, fmt.Sprintf("失败：%d 首（原地保留，等待处理）", failed))
		if firstReason != "" {
			lines = append(lines, "首个失败原因："+firstReason)
		}
	}
	return "【乐库医生】自动入库\n" + strings.Join(lines, "\n")
}

// JobBody 组装通知正文（纯函数，便于回归测试逐项核对计数）。
func JobBody(title, status string, sum core.Obj) string {
	got := int(core.NumOr(sum["downloaded"], 0))
	axis := int(core.NumOr(sum["axis_downloaded"], 0))
	fixed := int(core.NumOr(sum["fixed"], 0))
	formatted := int(core.NumOr(sum["formatted"], 0))
	tagged := int(core.NumOr(sum["tagged"], 0))
	covers := int(core.NumOr(sum["covers"], 0))
	resolved := int(core.NumOr(sum["album_resolved"], 0))
	albumFailed := int(core.NumOr(sum["album_failed"], 0))
	saveFailed := int(core.NumOr(sum["save_failed"], 0))
	failed := listCount(sum["failed"]) + int(core.NumOr(sum["download_failed"], 0))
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
	if resolved > 0 || albumFailed > 0 {
		lines = append(lines, fmt.Sprintf("专辑匹配：%d 张成功，%d 张未匹配", resolved, albumFailed))
	}
	if saveFailed > 0 {
		// 曲库保存失败是「已经动了文件但索引没落盘」，比未匹配更严重，必须单独露出来。
		lines = append(lines, fmt.Sprintf("曲库保存失败：%d 首（文件已处理，索引未落盘，请重试）", saveFailed))
	}
	if failed > 0 {
		// 全部失败时 downloaded 是 0，以前正文只写成功数，用户看不出「一首都没成」。
		lines = append(lines, fmt.Sprintf("下载/处理失败：%d 首", failed))
		if r := listFirstReason(sum["failed"]); r != "" {
			lines = append(lines, "首个失败原因："+r)
		}
	}
	if e := core.Str(sum["error"]); e != "" {
		lines = append(lines, "失败原因："+e)
	}
	return "【乐库医生】" + title + "\n" + strings.Join(lines, "\n")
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
	// album_failed / save_failed 也是「有结果」：整批专辑全没匹配上、或全部保存失败时，
	// 主结果计数都是 0，旧逻辑会因此一条通知都不发。
	for _, k := range []string{"downloaded", "axis_downloaded", "fixed", "formatted", "tagged", "covers",
		"album_resolved", "album_failed", "save_failed", "download_failed"} {
		total += int(core.NumOr(sum[k], 0))
	}
	// failed 是失败明细列表（下载/重试任务），有没有元素同样代表「有结果」：
	// 一次任务 0 成功、N 失败时主计数是 0，旧逻辑一条通知都不发。
	total += listCount(sum["failed"])
	if status == "done" && total == 0 {
		return false
	}
	return true
}

// listCount / listFirstReason 读取任务摘要里的失败明细（[]core.Obj 或
// []interface{}，历史快照两种都出现过）。
func listCount(v interface{}) int {
	switch x := v.(type) {
	case []core.Obj:
		return len(x)
	case []interface{}:
		return len(x)
	}
	return 0
}

func listFirstReason(v interface{}) string {
	switch x := v.(type) {
	case []core.Obj:
		if len(x) > 0 {
			return strings.TrimSpace(core.Str(x[0]["reason"]))
		}
	case []interface{}:
		if len(x) > 0 {
			if o, ok := x[0].(core.Obj); ok {
				return strings.TrimSpace(core.Str(o["reason"]))
			}
		}
	}
	return ""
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

// plainAuthInsecure 是用户显式选择「明文」时的 AUTH PLAIN 实现。
// 标准库 smtp.PlainAuth 在非 TLS 连接上会直接报错（防止明文口令被窃听），
// 但部分内网 SMTP 中继确实只支持明文；这里只跳过「必须 TLS」的本地检查，
// 仍校验服务器名，避免把口令发给意外解析到的别的主机。
type plainAuthInsecure struct {
	user, pass, host string
}

func (a *plainAuthInsecure) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !strings.EqualFold(server.Name, a.host) {
		return "", nil, fmt.Errorf("SMTP 服务器名不匹配：%s", server.Name)
	}
	return "PLAIN", []byte(a.user + "\x00" + a.user + "\x00" + a.pass), nil
}

func (a *plainAuthInsecure) Next(fromServer []byte, more bool) ([]byte, error) {
	if more {
		return nil, fmt.Errorf("SMTP 服务器要求额外的认证步骤，明文模式不支持")
	}
	return nil, nil
}

// portOr 读端口号：config.json 允许手改，端口写成字符串（"587"）时
// core.NumOr 会直接忽略并回退默认值，导致「明明填了 587 却连 465」。这里补上
// 字符串解析，非法值仍然回退默认。
func portOr(v interface{}, def int) int {
	if s := strings.TrimSpace(core.Str(v)); s != "" {
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			n := int(f)
			if n > 0 && n <= 65535 {
				return n
			}
			return def
		}
	}
	n := int(core.NumOr(v, float64(def)))
	if n <= 0 || n > 65535 {
		return def
	}
	return n
}

// smtpTarget 是一次邮件发送的配置：地址、账号与收发件人。
type smtpTarget struct {
	host, addr string
	user, pass string
	from       string
	to         []string
	tlsOn      bool
	port       int
}

func SendEmail(cfg core.Obj, subject, body string) error {
	n, _ := cfg["notify"].(core.Obj)
	t := smtpTargetFrom(n)
	if t.host == "" || MailAddress(t.from) == "" || len(t.to) == 0 {
		return fmt.Errorf("邮件通知未配置完整（host/from/to）")
	}
	conn, err := t.dial()
	if err != nil {
		return err
	}
	defer conn.Close()
	// 整个 SMTP 会话设总超时：连接建好后服务器若在 AUTH / DATA 阶段不回应，
	// 也不能让通知 goroutine 或 /api/notify/test 一直挂住。
	_ = conn.SetDeadline(time.Now().Add(smtpSessionTimeout))
	c, err := smtp.NewClient(conn, t.host)
	if err != nil {
		return err
	}
	defer c.Quit()
	if err := t.startTLS(c); err != nil {
		return err
	}
	if err := t.auth(c); err != nil {
		return err
	}
	if err := c.Mail(MailAddress(t.from)); err != nil {
		return err
	}
	for _, rcpt := range t.to {
		if err := c.Rcpt(MailAddress(rcpt)); err != nil {
			return err
		}
	}
	return t.send(c, HeaderSafe(subject), body)
}

// smtpTargetFrom 取邮件配置：收件人按逗号/分号列表拆，头部都做 HeaderSafe。
func smtpTargetFrom(n core.Obj) *smtpTarget {
	t := &smtpTarget{
		host:  core.Str(n["email_host"]),
		user:  core.Str(n["email_user"]),
		pass:  core.Str(n["email_pass"]),
		from:  core.Str(n["email_from"]),
		to:    SplitNotifyList(core.Str(n["email_to"])),
		tlsOn: true,
	}
	if t.from == "" {
		t.from = t.user
	}
	t.from = HeaderSafe(t.from)
	for i := range t.to {
		t.to[i] = HeaderSafe(t.to[i])
	}
	if b, ok := n["email_tls"].(bool); ok {
		t.tlsOn = b
	}
	t.port = portOr(n["email_port"], 465)
	t.addr = net.JoinHostPort(t.host, fmt.Sprintf("%d", t.port))
	return t
}

// dial 建连接：465 走隐式 TLS（用带 Dialer 的变体，避免永久挂住），其余明文握手。
func (t *smtpTarget) dial() (net.Conn, error) {
	if t.tlsOn && t.port == 465 {
		return tls.DialWithDialer(&net.Dialer{Timeout: smtpDialTimeout}, "tcp", t.addr, &tls.Config{ServerName: t.host})
	}
	return net.DialTimeout("tcp", t.addr, smtpDialTimeout)
}

// startTLS 非 465 的 TLS 端口走 STARTTLS；服务器不支持就直接停发，不降级到明文。
func (t *smtpTarget) startTLS(c *smtp.Client) error {
	if !t.tlsOn || t.port == 465 {
		return nil
	}
	if ok, _ := c.Extension("STARTTLS"); !ok {
		return fmt.Errorf("SMTP 服务器不支持 STARTTLS，已停止发送")
	}
	return c.StartTLS(&tls.Config{ServerName: t.host})
}

// auth 有账号才登录；关掉 TLS 时用不要求 TLS 的 PLAIN 实现，否则 PlainAuth 会拒绝。
func (t *smtpTarget) auth(c *smtp.Client) error {
	if t.user == "" {
		return nil
	}
	if ok, _ := c.Extension("AUTH"); !ok {
		return fmt.Errorf("SMTP 服务器不支持 AUTH，已停止发送")
	}
	var auth smtp.Auth = smtp.PlainAuth("", t.user, t.pass, t.host)
	if !t.tlsOn {
		auth = &plainAuthInsecure{user: t.user, pass: t.pass, host: t.host}
	}
	return c.Auth(auth)
}

// send 写 DATA 段：头部 + 空行 + 正文，写完关闭数据通道。
func (t *smtpTarget) send(c *smtp.Client, subject, body string) error {
	w, err := c.Data()
	if err != nil {
		return err
	}
	hdr := []string{
		"From: " + t.from,
		"To: " + strings.Join(t.to, ", "),
		"Subject: " + mime.QEncoding.Encode("UTF-8", subject),
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=UTF-8",
		"Content-Transfer-Encoding: 8bit",
		"Date: " + time.Now().Format(time.RFC1123Z),
		"Message-ID: <" + RandomHex(8) + "@MusicLibDoc>",
		"",
		body,
	}
	if _, err := w.Write([]byte(strings.Join(hdr, "\r\n"))); err != nil {
		return err
	}
	return w.Close()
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

// wecomTextMaxBytes 是企业微信 text 消息 content 的字节上限（2048），
// 这里留 40 字节余量给结尾的省略号。
const wecomTextMaxBytes = 2008

// truncateUTF8Bytes 按字节截断但只切在 rune 边界上，超限时补省略号。
func truncateUTF8Bytes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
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
	// 企业微信 text 的 content 上限是 2048 **字节**，不是字符。按 3500 个字符截断
	// 时，中文摘要实际有 6000~10000 字节，请求被平台直接拒掉、通知静默失败。
	content = truncateUTF8Bytes(content, wecomTextMaxBytes)
	payload := core.Obj{"msgtype": "text", "text": core.Obj{"content": content}}
	b, _ := json.Marshal(payload)
	// 通知测试是同步请求，webhook 卡住时不能让接口永久挂起。
	ctx, cancel := context.WithTimeout(context.Background(), notifyHTTPTimeout)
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
			out["email_code"] = "notify_failed"
			out["email_params"] = core.DetailParams(err)
		} else {
			out["email"] = "已发送"
			out["email_code"] = "notify_sent"
		}
	} else if channel == "" {
		out["email"] = "未启用"
		out["email_code"] = "notify_disabled"
	}
	if testWecom {
		if err := SendWecom(cfg, body); err != nil {
			out["wecom"] = "失败：" + err.Error()
			out["wecom_code"] = "notify_failed"
			out["wecom_params"] = core.DetailParams(err)
		} else {
			out["wecom"] = "已发送"
			out["wecom_code"] = "notify_sent"
		}
	} else if channel == "" {
		out["wecom"] = "未启用"
		out["wecom_code"] = "notify_disabled"
	}
	return out
}

func RandomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
