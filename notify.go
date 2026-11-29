package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"
)

// sendJobNotification 只发任务级摘要，不逐首刷屏；邮件和企业微信都异步发出。
func sendJobNotification(snap Obj) {
	if snap == nil {
		return
	}
	cfg := loadConfig()
	n, _ := cfg["notify"].(Obj)
	if n == nil {
		return
	}
	status := str(snap["status"])
	kind := str(snap["kind"])
	title := str(snap["title"])
	sum, _ := snap["summary"].(Obj)
	if sum == nil {
		sum = Obj{}
	}
	if !notifyGate(n, status, kind, sum) {
		return
	}
	got := int(numOr(sum["downloaded"], 0))
	axis := int(numOr(sum["axis_downloaded"], 0))
	fixed := int(numOr(sum["fixed"], 0))
	formatted := int(numOr(sum["formatted"], 0))
	tagged := int(numOr(sum["tagged"], 0))
	covers := int(numOr(sum["covers"], 0))
	resolved := int(numOr(sum["album_resolved"], 0))
	lines := []string{
		fmt.Sprintf("状态：%s", map[string]string{"done": "完成", "error": "失败", "cancelled": "已取消"}[status]),
		fmt.Sprintf("范围：%s", str(sum["scope"])),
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
		lines = append(lines, fmt.Sprintf("专辑匹配：%d 张成功，%d 张未匹配", resolved, int(numOr(sum["album_failed"], 0))))
	}
	if e := str(sum["error"]); e != "" {
		lines = append(lines, "失败原因："+e)
	}
	body := "【乐库医生】" + title + "\n" + strings.Join(lines, "\n")
	subject := "【乐库医生】" + title + " · " + map[string]string{"done": "完成", "error": "失败", "cancelled": "已取消"}[status]
	go func() {
		if truthy(n["email_enabled"]) {
			if err := sendEmail(cfg, subject, body); err != nil {
				logf("WARN", "邮件通知失败："+err.Error())
			}
		}
		if truthy(n["wecom_enabled"]) {
			if err := sendWecom(cfg, body); err != nil {
				logf("WARN", "企业微信通知失败："+err.Error())
			}
		}
	}()
}

// notifyGate 判断一次任务是否值得发通知（纯逻辑，便于回归测试）。
// 失败任务单独走 on_error；专辑匹配成功也计入「有结果」。
func notifyGate(n Obj, status, kind string, sum Obj) bool {
	if b, _ := sum["dry_run"].(bool); b {
		return false
	}
	// 即使下载/自动任务的日常开关没开，只要勾了"出错时通知"，失败也要发出去，
	// 否则 on_download / on_auto 会把 on_error 吞掉。
	errorWanted := status == "error" && truthy(n["on_error"])
	if status == "error" && !errorWanted {
		return false
	}
	if kind == "download" && !truthy(n["on_download"]) && !errorWanted {
		return false
	}
	if kind == "auto" && !truthy(n["on_auto"]) && !errorWanted {
		return false
	}
	total := 0
	for _, k := range []string{"downloaded", "axis_downloaded", "fixed", "formatted", "tagged", "covers", "album_resolved"} {
		total += int(numOr(sum[k], 0))
	}
	if status == "done" && total == 0 {
		return false
	}
	return true
}

func headerSafe(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
}

func mailAddress(s string) string {
	// 设置页允许写「乐库医生 <mail@example.com>」，但 SMTP 信封只接受裸地址。
	if a, err := mail.ParseAddress(strings.TrimSpace(s)); err == nil {
		return a.Address
	}
	return strings.TrimSpace(s)
}

func sendEmail(cfg Obj, subject, body string) error {
	n, _ := cfg["notify"].(Obj)
	host := str(n["email_host"])
	port := int(numOr(n["email_port"], 465))
	user := str(n["email_user"])
	pass := str(n["email_pass"])
	from := str(n["email_from"])
	if from == "" {
		from = user
	}
	from = headerSafe(from)
	to := splitNotifyList(str(n["email_to"]))
	for i := range to {
		to[i] = headerSafe(to[i])
	}
	subject = headerSafe(subject)
	if host == "" || mailAddress(from) == "" || len(to) == 0 {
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
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(conf); err != nil {
				return err
			}
		}
	}
	if user != "" {
		if ok, _ := c.Extension("AUTH"); ok {
			if err := c.Auth(smtp.PlainAuth("", user, pass, host)); err != nil {
				return err
			}
		}
	}
	if err := c.Mail(mailAddress(from)); err != nil {
		return err
	}
	for _, rcpt := range to {
		if err := c.Rcpt(mailAddress(rcpt)); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	msgID := randomHex(8)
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

func sendWecom(cfg Obj, content string) error {
	n, _ := cfg["notify"].(Obj)
	hook := str(n["wecom_webhook"])
	if hook == "" {
		return fmt.Errorf("企业微信 webhook 未配置")
	}
	if len([]rune(content)) > 3500 {
		content = string([]rune(content)[:3500]) + "…"
	}
	payload := Obj{"msgtype": "text", "text": Obj{"content": content}}
	b, _ := json.Marshal(payload)
	// 通知测试是同步请求，webhook 卡住时不能让接口永久挂起。
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	resp, err := postJSONCtx(ctx, cfg, hook, b, map[string]string{"Content-Type": "application/json"}, "")
	if err != nil {
		return err
	}
	var r map[string]interface{}
	if json.Unmarshal(resp, &r) == nil {
		if code := int(numOr(r["errcode"], 0)); code != 0 {
			return fmt.Errorf("企业微信返回 errcode=%d %s", code, str(r["errmsg"]))
		}
	}
	return nil
}

func sendNotifyTest(cfg Obj, channel string) Obj {
	n, _ := cfg["notify"].(Obj)
	channel = strings.ToLower(strings.TrimSpace(channel))
	// 明确指定通道时，即使开关没勾也照样测试，方便先验证配置再启用。
	testEmail := channel == "email" || (channel == "" && truthy(n["email_enabled"]))
	testWecom := channel == "wecom" || (channel == "" && truthy(n["wecom_enabled"]))
	out := Obj{}
	body := "【乐库医生】这是一条通知测试消息。\n如果你收到，说明通知配置已经生效。"
	if testEmail {
		if err := sendEmail(cfg, "【乐库医生】通知测试", body); err != nil {
			out["email"] = "失败：" + err.Error()
		} else {
			out["email"] = "已发送"
		}
	} else if channel == "" {
		out["email"] = "未启用"
	}
	if testWecom {
		if err := sendWecom(cfg, body); err != nil {
			out["wecom"] = "失败：" + err.Error()
		} else {
			out["wecom"] = "已发送"
		}
	} else if channel == "" {
		out["wecom"] = "未启用"
	}
	return out
}

func splitNotifyList(s string) []string {
	var out []string
	for _, x := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == ' ' }) {
		x = strings.TrimSpace(x)
		if x != "" {
			out = append(out, x)
		}
	}
	return out
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
