package notify

// SendEmail 与 SendNotifyTest 的「真的发出去」分支一直没覆盖：现有的守卫用例
// 只验证「配置不全就报错」，而 SMTP 会话本身（AUTH → MAIL → RCPT → DATA 头格式）
// 恰恰是最容易写错、又只有用户报「收不到邮件」时才暴露的部分。
// 这里起一个本地假 SMTP 服务，把整段会话跑通，并顺带覆盖 STARTTLS / AUTH 缺失
// 两条拒绝分支——它们是企业邮箱配错时最常见的两种失败。

import (
	"bufio"
	"encoding/json"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

// smtpOpts 控制假服务对外声称的能力。
type smtpOpts struct {
	startTLS bool
	auth     bool
}

// fakeSMTP 起一个只够 net/smtp 客户端用的极简 SMTP 服务，返回监听地址与
// 收到的 DATA 正文（每条一元素，容量 2）。
func fakeSMTP(t *testing.T, o smtpOpts) (string, chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("起假 SMTP 失败：%v", err)
	}
	bodies := make(chan string, 2)
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveSMTP(conn, o, bodies)
		}
	}()
	return ln.Addr().String(), bodies
}

func serveSMTP(conn net.Conn, o smtpOpts, bodies chan string) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	w := bufio.NewWriter(conn)
	say := func(s string) {
		_, _ = w.WriteString(s)
		_ = w.Flush()
	}
	say("220 fake.localhost ESMTP\r\n")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
			caps := []string{"250-fake.localhost"}
			if o.startTLS {
				caps = append(caps, "250-STARTTLS")
			}
			if o.auth {
				caps = append(caps, "250-AUTH PLAIN")
			}
			caps = append(caps, "250 OK")
			say(strings.Join(caps, "\r\n") + "\r\n")
		case strings.HasPrefix(cmd, "AUTH"):
			if !o.auth {
				say("502 不支持 AUTH\r\n")
				continue
			}
			if strings.HasPrefix(cmd, "AUTH PLAIN ") {
				say("235 Authentication succeeded\r\n")
				continue
			}
			say("334 \r\n")
			if _, err := r.ReadString('\n'); err != nil {
				return
			}
			say("235 Authentication succeeded\r\n")
		case strings.HasPrefix(cmd, "MAIL FROM"):
			say("250 OK\r\n")
		case strings.HasPrefix(cmd, "RCPT TO"):
			say("250 OK\r\n")
		case strings.HasPrefix(cmd, "DATA"):
			say("354 结束输入 .\r\n")
			var b strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if strings.TrimRight(l, "\r\n") == "." {
					break
				}
				b.WriteString(l)
			}
			select {
			case bodies <- b.String():
			default:
			}
			say("250 OK queued\r\n")
		case strings.HasPrefix(cmd, "QUIT"):
			say("221 bye\r\n")
			return
		case strings.HasPrefix(cmd, "RSET"), strings.HasPrefix(cmd, "NOOP"):
			say("250 OK\r\n")
		default:
			say("250 OK\r\n")
		}
	}
}

// emailCfg 拼一份指向假 SMTP 的配置；tlsOn=false 走明文分支（不依赖证书）。
func emailCfg(addr string, tlsOn bool) map[string]any {
	host, portStr, _ := net.SplitHostPort(addr)
	port, _ := strconv.Atoi(portStr)
	return map[string]any{
		"notify": map[string]any{
			"email_host": host,
			"email_port": port,
			"email_user": "sender@example.com",
			"email_pass": "s3cret",
			"email_from": "乐库医生 <sender@example.com>",
			"email_to":   "a@example.com, b@example.com",
			"email_tls":  tlsOn,
		},
	}
}

func TestPortOrAcceptsStringAndRejectsGarbage(t *testing.T) {
	// config.json 是给人手改的：端口被写成字符串（或带空格）时不能静默回退 465。
	cases := []struct {
		in   interface{}
		want int
	}{
		{"587", 587},
		{" 2525 ", 2525},
		{465, 465},
		{json.Number("1025"), 1025},
		{"", 465},
		{"abc", 465},
		{0, 465},
		{-1, 465},
		{"70000", 465},
		{nil, 465},
	}
	for _, c := range cases {
		if got := portOr(c.in, 465); got != c.want {
			t.Fatalf("portOr(%#v) = %d，期望 %d", c.in, got, c.want)
		}
	}
}

func TestSendEmailFullSession(t *testing.T) {
	notifyEnv(t)
	addr, bodies := fakeSMTP(t, smtpOpts{auth: true})

	// 明文分支（tls=false，端口不是 465）走 plainAuthInsecure：
	// 它要求服务器名与配置一致，这里两边都是 127.0.0.1。
	if err := SendEmail(configFromMap(emailCfg(addr, false)), "【乐库医生】通知", "正文内容"); err != nil {
		t.Fatalf("整段 SMTP 会话应当成功：%v", err)
	}

	select {
	case body := <-bodies:
		if !strings.Contains(body, "Subject: ") {
			t.Fatalf("DATA 里必须有 Subject 头：%q", body)
		}
		if !strings.Contains(body, "MIME-Version: 1.0") || !strings.Contains(body, "Message-ID: <") {
			t.Fatalf("DATA 里缺少 MIME 头：%q", body)
		}
		if !strings.Contains(body, "正文内容") {
			t.Fatalf("正文没被写进 DATA：%q", body)
		}
		if !strings.Contains(body, "To: a@example.com, b@example.com") {
			t.Fatalf("多发件人应当都在 To 头里：%q", body)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("假 SMTP 没有收到 DATA")
	}
}

func TestSendEmailRefusesStartTLSMissing(t *testing.T) {
	notifyEnv(t)
	addr, _ := fakeSMTP(t, smtpOpts{auth: true}) // 不宣称 STARTTLS

	// 开了加密但不是 465 端口 → 必须 STARTTLS；服务器不支持就停，不能明文发出去。
	err := SendEmail(configFromMap(emailCfg(addr, true)), "主题", "正文")
	if err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("应当因缺少 STARTTLS 报错，实际 %v", err)
	}
}

func TestSendEmailRefusesAuthMissing(t *testing.T) {
	notifyEnv(t)
	addr, _ := fakeSMTP(t, smtpOpts{auth: false})

	cfg := emailCfg(addr, false)
	cfg["notify"].(map[string]any)["email_user"] = "sender@example.com"
	// 配了用户名却没有 AUTH 能力：直接报错，不能当成匿名发送悄悄丢掉。
	err := SendEmail(configFromMap(cfg), "主题", "正文")
	if err == nil || !strings.Contains(err.Error(), "AUTH") {
		t.Fatalf("应当因缺少 AUTH 报错，实际 %v", err)
	}
}

func TestSendNotifyTestEmailChannel(t *testing.T) {
	notifyEnv(t)
	addr, bodies := fakeSMTP(t, smtpOpts{auth: true})

	// 显式指定 email 通道：即使 email_enabled 没勾也要发（先验证配置再启用）。
	out := SendNotifyTest(configFromMap(emailCfg(addr, false)), "email")
	if code := out.EmailCode; code != "notify_sent" {
		t.Fatalf("应当记 notify_sent，实际 %q（%v）", code, out.Email)
	}
	select {
	case <-bodies:
	case <-time.After(5 * time.Second):
		t.Fatal("测试通知没有真的发出")
	}

	// 同一份配置把 host 改坏：返回失败码并带结构化参数，前端可以本地化。
	bad := emailCfg(addr, false)
	bad["notify"].(map[string]any)["email_host"] = "127.0.0.1"
	bad["notify"].(map[string]any)["email_port"] = 1
	out = SendNotifyTest(configFromMap(bad), "email")
	if code := out.EmailCode; code != "notify_failed" {
		t.Fatalf("连接失败应记 notify_failed，实际 %q", code)
	}
	if len(out.EmailParams) == 0 {
		t.Fatalf("失败时应当带 email_params：%v", out)
	}
}
