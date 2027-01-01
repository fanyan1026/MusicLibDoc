package readmodel

// 配置读模型投影：页面读取配置时剥离口令/凭据/只写字段，访客再裁剪为最小启动配置。
// 运行时端口展示值由调用方传入，应用层不依赖 HTTP 包内进程级监听状态。

import (
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
)

// clientConfigTopKeyAllowed 是 GET /api/config 下发客户端时的顶层字段白名单。
// 除明确列出的配置项与投影运行时字段外，旧版本/手改配置/插件残留的未知顶层键
// 一律丢弃，避免黑名单漏项把未知凭据原样带回页面。
func clientConfigTopKeyAllowed(k string) bool {
	switch k {
	case "music_dirs", "allowed_symlink_dirs", "providers", "cookies", "artist_aliases",
		"artist_alias_seed", "net", "lrclib", "min_match_score", "skip_hidden",
		"scan_workers", "scan_pace", "exclude_dirs", "rename_audio_with_lrc",
		"verify_skip_instrumental", "write_instrumental_lrc", "tag_write", "username",
		"gateway_admins", "jobs", "auto_scrape", "watch", "organize", "notify",
		"trusted_proxies", "must_change_password",
		"listen_port", "listen_port_saved", "listen_port_restart_required":
		return true
	}
	return false
}

// ProjectClientConfig 脱敏页面可见配置：去掉口令哈希、第三方凭据与写保护字段。
// shownPort/savedPort/restartRequired 来自实际运行端口与已保存端口的对比。
func ProjectClientConfig(cp map[string]any, shownPort, savedPort int, restartRequired bool) map[string]any {
	projected := make(map[string]any, len(cp))
	for k, v := range cp {
		if clientConfigTopKeyAllowed(k) {
			projected[k] = v
		}
	}
	cp = projected
	cp["listen_port"] = shownPort
	cp["listen_port_saved"] = savedPort
	cp["listen_port_restart_required"] = restartRequired
	if n, ok := cp["notify"].(map[string]any); ok {
		n2 := core.CopyObj(n)
		n2["email_pass_set"] = core.Str(n2["email_pass"]) != ""
		delete(n2, "email_pass")
		n2["wecom_webhook_set"] = core.Str(n2["wecom_webhook"]) != ""
		delete(n2, "wecom_webhook")
		cp["notify"] = n2
	}
	if c, ok := cp["cookies"].(map[string]any); ok {
		flags := map[string]any{}
		sizes := map[string]any{}
		// 要脱敏的 Cookie 键同样来自注册表（有 Cookie 键的平台才算）。
		// 输出用白名单重建，不直接拷贝原 map：旧版本/插件残留的未注册 Cookie
		// 键也绝不能随 /api/config 回传明文。
		for _, s := range provider.Sources() {
			if s.CookieKey == "" {
				continue
			}
			k := s.CookieKey
			raw := core.Str(c[k])
			flags[k+"_set"] = raw != ""
			// 只回传字符数，绝不回传明文：前端据此显示「已保存（N 字符）」，
			// 让用户能确认 Cookie 确实存上了，又不会把凭据暴露给页面。
			sizes[k] = len([]rune(raw))
		}
		cp["cookies"] = map[string]any{"set": flags, "len": sizes}
	}
	if n, ok := cp["net"].(map[string]any); ok {
		n2 := core.CopyObj(n)
		proxy := core.Str(n2["proxy"])
		n2["proxy_set"] = strings.TrimSpace(proxy) != ""
		// 代理 URL 常带 user:pass，和 Cookie / SMTP 密码一样按只写字段处理。
		delete(n2, "proxy")
		cp["net"] = n2
	}
	return cp
}

// ProjectViewerConfig 只给只读访客前端启动所需的最小配置，管理员名单、通知、
// Cookie、代理等设置一律不下发。入参必须是已按客户端规则脱敏且归调用方所有的副本。
func ProjectViewerConfig(cp map[string]any) map[string]any {
	for _, k := range []string{"gateway_admins", "notify", "cookies", "proxy", "trusted_proxies"} {
		delete(cp, k)
	}
	// 代理地址已由客户端投影按只写字段脱敏（只保留 net.proxy_set）。
	// 音乐目录是 NAS 绝对路径，普通访客只需要浏览曲库，不需要部署目录结构。
	// 保留一个空数组给前端 settings 渲染，另给数量用于显示“已配置 N directories”。
	if dirs := core.ParseStringList(cp["music_dirs"]); len(dirs) > 0 {
		cp["music_dirs_redacted"] = len(dirs)
	}
	cp["music_dirs"] = []interface{}{}
	// 排除目录、允许软链目录同样是 NAS 绝对路径/目录名配置，访客只需空数组占位。
	cp["exclude_dirs"] = []interface{}{}
	cp["allowed_symlink_dirs"] = []interface{}{}
	// LRCLIB 联系邮箱属于用户个人信息，只读访客不需要；保留 app_id 供设置页展示。
	if lr, ok := cp["lrclib"].(map[string]any); ok {
		lr2 := core.CopyObj(lr)
		delete(lr2, "contact")
		cp["lrclib"] = lr2
	}
	// 整理的目标目录/收件箱、自定义 ffmpeg 路径同样是 NAS 绝对路径：访客能
	// 看到就等于把目录结构漏出去，抹掉路径、只留「是否已配置」。
	if o, ok := cp["organize"].(map[string]any); ok {
		o2 := core.CopyObj(o)
		o2["root_set"] = core.Str(o2["root"]) != ""
		o2["inbox_set"] = core.Str(o2["inbox"]) != ""
		o2["ffmpeg_path_set"] = strings.TrimSpace(core.Str(o2["ffmpeg_path"])) != ""
		o2["ffprobe_path_set"] = strings.TrimSpace(core.Str(o2["ffprobe_path"])) != ""
		o2["root"] = ""
		o2["inbox"] = ""
		o2["ffmpeg_path"] = ""
		o2["ffprobe_path"] = ""
		cp["organize"] = o2
	}
	// 自动刮削摘要里保存了底层任务错误原文（可能带数据目录绝对路径），
	// 访客读配置和 /api/auto-scrape 时都不能原样下发。
	if a, ok := cp["auto_scrape"].(map[string]any); ok {
		cp["auto_scrape"] = MaskAutoScrapeValue(core.CopyObj(a))
	}
	return cp
}

// MaskAutoScrapeValue 递归脱敏自动刮削配置/快照里的自由文本；数字、布尔值原样保留。
func MaskAutoScrapeValue(v interface{}) interface{} {
	switch x := v.(type) {
	case string:
		return MaskNoteText(x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = MaskAutoScrapeValue(e)
		}
		return out
	case model.NoteParams:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = MaskAutoScrapeValue(e)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = MaskAutoScrapeValue(e)
		}
		return out
	case []string:
		out := make([]string, len(x))
		for i, e := range x {
			out[i] = MaskNoteText(e)
		}
		return out
	default:
		return v
	}
}

// MaskAutoScrapeParts 对自动刮削摘要的分段数组逐项脱敏。返回类型固定为
// []interface{}，调用方不需要对 MaskAutoScrapeValue 的 interface{} 结果做类型
// 断言——断言失败就跳过赋值，会把未脱敏原文原样下发给只读访客（fail-open）。
func MaskAutoScrapeParts(parts []interface{}) []interface{} {
	out := make([]interface{}, len(parts))
	for i, e := range parts {
		out[i] = MaskAutoScrapeValue(e)
	}
	return out
}
