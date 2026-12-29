package notify

import (
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// NotifySettings 是通知发送的开关快照：哪些通道启用、哪些任务结束时要通知。
type NotifySettings struct {
	EmailEnabled bool
	WecomEnabled bool
	OnDownload   bool
	OnAuto       bool
	OnError      bool
	OnIngest     bool
}

// EmailSettings 是 SMTP 发送配置（不含启用开关，开关在 NotifySettings）。
type EmailSettings struct {
	Host string
	Port int
	User string
	Pass string
	From string
	To   []string
	TLS  bool
}

// WecomSettings 是企业微信机器人配置（不含启用开关，开关在 NotifySettings）。
type WecomSettings struct {
	Webhook string
}

// NetworkSettings 是通知外发 HTTP 客户端需要的网络偏好。
type NetworkSettings struct {
	PreferIPv4 bool
	Proxy      string
}

// Config 是通知域的类型化配置快照，由 ConfigFrom 从原始配置解析一次。
type Config struct {
	Notify    NotifySettings
	Email     EmailSettings
	Wecom     WecomSettings
	Net       NetworkSettings
	hasNotify bool
}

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

// ConfigFromSnapshot 从类型化配置快照构造通知域配置：默认值、端口回退和
// 布尔默认都已在 store 解析时落地，这里不再重复补默认值。
func ConfigFromSnapshot(cfg *store.Config) Config {
	if cfg == nil {
		cfg = store.ConfigFromObj(nil)
	}
	n := cfg.Notify
	return Config{
		Notify: NotifySettings{
			EmailEnabled: n.EmailEnabled,
			WecomEnabled: n.WeComEnabled,
			OnDownload:   n.OnDownload,
			OnAuto:       n.OnAuto,
			OnError:      n.OnError,
			OnIngest:     n.OnIngest,
		},
		Email: EmailSettings{
			Host: n.EmailHost,
			Port: n.EmailPort,
			User: n.EmailUser,
			Pass: n.EmailPass,
			From: n.EmailFrom,
			To:   SplitNotifyList(n.EmailTo),
			TLS:  n.EmailTLS,
		},
		Wecom:     WecomSettings{Webhook: n.WeComWebhook},
		Net:       NetworkSettings{PreferIPv4: cfg.Net.PreferIPv4, Proxy: strings.TrimSpace(cfg.Net.Proxy)},
		hasNotify: n.Present,
	}
}
