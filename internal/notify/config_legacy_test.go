package notify

import (
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// configFromMap 是测试用于校验默认值口径的原始 map 解析参照；生产路径统一
// 先经 store.ConfigFromObj 得到类型化快照，再用 ConfigFromSnapshot 派生。
func configFromMap(cfg map[string]any) Config {
	n, _ := cfg["notify"].(map[string]any)
	c := Config{
		Notify: NotifySettings{
			EmailEnabled: core.Truthy(n["email_enabled"]),
			WecomEnabled: core.Truthy(n["wecom_enabled"]),
			OnDownload:   core.Truthy(n["on_download"]),
			OnAuto:       core.Truthy(n["on_auto"]),
			OnError:      core.Truthy(n["on_error"]),
			OnIngest:     core.Truthy(n["on_ingest"]),
		},
		Email: EmailSettings{
			Host: core.Str(n["email_host"]),
			Port: portOr(n["email_port"], 465),
			User: core.Str(n["email_user"]),
			Pass: core.Str(n["email_pass"]),
			From: core.Str(n["email_from"]),
			To:   SplitNotifyList(core.Str(n["email_to"])),
			TLS:  true,
		},
		Wecom:     WecomSettings{Webhook: core.Str(n["wecom_webhook"])},
		Net:       NetworkSettings{PreferIPv4: true},
		hasNotify: n != nil,
	}
	if b, ok := n["email_tls"].(bool); ok {
		c.Email.TLS = b
	}
	if netCfg, ok := cfg["net"].(map[string]any); ok {
		if b, ok := netCfg["prefer_ipv4"].(bool); ok {
			c.Net.PreferIPv4 = b
		}
		c.Net.Proxy = strings.TrimSpace(core.Str(netCfg["proxy"]))
	}
	return c
}
