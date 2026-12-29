package notify

import (
	"testing"
)

func TestConfigFromDefaultsAndValues(t *testing.T) {
	defaults := configFromMap(map[string]any{})
	if defaults.hasNotify {
		t.Fatal("缺少 notify 段时不应标记为已配置")
	}
	if !defaults.Email.TLS || defaults.Email.Port != 465 {
		t.Fatalf("邮件默认值应保持 TLS + 465，实际 TLS=%v port=%d", defaults.Email.TLS, defaults.Email.Port)
	}
	if !defaults.Net.PreferIPv4 {
		t.Fatal("网络默认应优先 IPv4")
	}

	full := configFromMap(map[string]any{
		"notify": map[string]any{
			"email_enabled": true, "wecom_enabled": "1",
			"on_download": true, "on_auto": true, "on_error": true, "on_ingest": true,
			"email_host": "smtp.example.com", "email_port": "587",
			"email_user": "u", "email_pass": "p", "email_from": "a@b.c",
			"email_to": "x@y.z; z@y.z", "email_tls": false,
			"wecom_webhook": "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=k",
		},
		"net": map[string]any{"prefer_ipv4": false, "proxy": " 127.0.0.1:8080 "},
	})
	if !full.hasNotify {
		t.Fatal("存在 notify 段时应标记为已配置")
	}
	if !full.Notify.EmailEnabled || !full.Notify.WecomEnabled || !full.Notify.OnDownload ||
		!full.Notify.OnAuto || !full.Notify.OnError || !full.Notify.OnIngest {
		t.Fatalf("通知开关解析不完整：%+v", full.Notify)
	}
	if full.Email.Host != "smtp.example.com" || full.Email.Port != 587 || full.Email.TLS {
		t.Fatalf("邮件字段解析不符合预期：%+v", full.Email)
	}
	if len(full.Email.To) != 2 || full.Email.To[0] != "x@y.z" || full.Email.To[1] != "z@y.z" {
		t.Fatalf("收件人应按分号拆分：%v", full.Email.To)
	}
	if full.Net.PreferIPv4 || full.Net.Proxy != "127.0.0.1:8080" {
		t.Fatalf("网络字段解析不符合预期：%+v", full.Net)
	}
}
