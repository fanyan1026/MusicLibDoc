package readmodel

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/provider"
)

func TestLibraryRawViewJSON(t *testing.T) {
	if got := string(mustJSON(t, LibraryRawView{})); got != "null" {
		t.Fatalf("nil raw 应序列化为 null，实际 %s", got)
	}
	raw := map[string]any{"id": "root", "count": 2}
	got := string(mustJSON(t, NewLibraryRawView(raw)))
	if got != `{"count":2,"id":"root"}` {
		t.Fatalf("LibraryRawView JSON 应保持 raw 原样：%s", got)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("序列化失败：%v", err)
	}
	return b
}

func TestConfigProjectionMasksSecretsAndPaths(t *testing.T) {
	cookieKey := ""
	for _, s := range provider.Sources() {
		if s.CookieKey != "" {
			cookieKey = s.CookieKey
			break
		}
	}
	cookies := map[string]any{}
	if cookieKey != "" {
		cookies[cookieKey] = "COOKIE-SECRET-VALUE"
	}

	cp := map[string]any{
		"access_token":         "TOKEN-SECRET",
		"setup_code_hash":      "SETUP-HASH",
		"access_token_hash":    "TOKEN-HASH",
		"legacy_plugin_secret": "PLUGIN-SECRET",
		"music_dirs":           []interface{}{"/vol1/music/a", "/vol1/music/b"},
		"exclude_dirs":         []interface{}{"/vol1/private"},
		"allowed_symlink_dirs": []interface{}{"/vol1/link"},
		"gateway_admins":       []interface{}{"admin@example.com"},
		"trusted_proxies":      []interface{}{"10.0.0.1"},
		"notify": map[string]any{
			"email_pass":    "SMTP-SECRET",
			"wecom_webhook": "https://qyapi.example.com/webhook/SECRET",
		},
		"cookies": cookies,
		"net":     map[string]any{"proxy": "http://user:PROXY-SECRET@proxy.local:8080"},
		"lrclib":  map[string]any{"contact": "owner@example.com", "app_id": "MusicLibDoc"},
		"organize": map[string]any{
			"root": "/vol1/music", "inbox": "/vol1/inbox",
			"ffmpeg_path": "/usr/local/bin/ffmpeg", "ffprobe_path": "/usr/local/bin/ffprobe",
		},
		"auto_scrape": map[string]any{
			"last_error": "/vol1/data/auto-scrape/cache.json 读取失败",
			"count":      2,
		},
	}

	client := ProjectClientConfig(cp, 8099, 8098, true)
	if client["listen_port"] != 8099 || client["listen_port_saved"] != 8098 || client["listen_port_restart_required"] != true {
		t.Fatalf("端口投影字段不对：%+v", client)
	}
	for _, k := range []string{"access_token", "access_token_hash", "setup_code_hash", "music_dirs_user_set", "legacy_plugin_secret"} {
		if _, ok := client[k]; ok {
			t.Fatalf("客户端投影不应保留 %s", k)
		}
	}
	notify := client["notify"].(map[string]any)
	if _, ok := notify["email_pass"]; ok {
		t.Fatal("客户端投影不应保留 SMTP 密码")
	}
	if notify["email_pass_set"] != true || notify["wecom_webhook_set"] != true {
		t.Fatalf("应保留只写凭据的 set 标记：%+v", notify)
	}
	if _, ok := notify["wecom_webhook"]; ok {
		t.Fatal("客户端投影不应保留 webhook 明文")
	}
	netCfg := client["net"].(map[string]any)
	if _, ok := netCfg["proxy"]; ok || netCfg["proxy_set"] != true {
		t.Fatalf("代理地址应只保留 set 标记：%+v", netCfg)
	}
	clientJSON := string(mustJSON(t, client))
	for _, secret := range []string{
		"TOKEN-SECRET", "SETUP-HASH", "TOKEN-HASH", "SMTP-SECRET",
		"https://qyapi.example.com/webhook/SECRET", "PROXY-SECRET", "COOKIE-SECRET-VALUE",
	} {
		if strings.Contains(clientJSON, secret) {
			t.Fatalf("客户端投影泄露凭据 %s：%s", secret, clientJSON)
		}
	}
	if cookieKey != "" {
		ck := client["cookies"].(map[string]any)
		if ck["set"].(map[string]any)[cookieKey+"_set"] != true {
			t.Fatalf("Cookie set 标记缺失：%+v", ck)
		}
	}

	viewer := ProjectViewerConfig(coreCopyMap(t, client))
	viewerJSON := string(mustJSON(t, viewer))
	for _, k := range []string{"gateway_admins", "notify", "cookies", "proxy", "trusted_proxies"} {
		if _, ok := viewer[k]; ok {
			t.Fatalf("访客配置不应下发 %s", k)
		}
	}
	if viewer["music_dirs"].([]interface{}) == nil || len(viewer["music_dirs"].([]interface{})) != 0 || viewer["music_dirs_redacted"] != 2 {
		t.Fatalf("访客音乐目录应脱敏为空数组加数量：%+v", viewer)
	}
	if len(viewer["exclude_dirs"].([]interface{})) != 0 || len(viewer["allowed_symlink_dirs"].([]interface{})) != 0 {
		t.Fatalf("访客排除/白名单目录应为空：%+v", viewer)
	}
	lr := viewer["lrclib"].(map[string]any)
	if _, ok := lr["contact"]; ok || lr["app_id"] != "MusicLibDoc" {
		t.Fatalf("访客 LRCLIB 配置应删掉联系邮箱：%+v", lr)
	}
	org := viewer["organize"].(map[string]any)
	if org["root"] != "" || org["inbox"] != "" || org["ffmpeg_path"] != "" || org["ffprobe_path"] != "" ||
		org["root_set"] != true || org["inbox_set"] != true {
		t.Fatalf("访客整理路径应只留 set 标记：%+v", org)
	}
	if strings.Contains(viewerJSON, "/vol1/") || strings.Contains(viewerJSON, "owner@example.com") {
		t.Fatalf("访客配置泄露路径或个人信息：%s", viewerJSON)
	}
	if !strings.Contains(viewerJSON, "cache.json") || strings.Contains(viewerJSON, "/vol1/data") {
		t.Fatalf("访客自动刮削错误应保留文件名但脱敏绝对路径：%s", viewerJSON)
	}

	parts := MaskAutoScrapeParts([]interface{}{"/vol1/data/x.json", map[string]any{"err": "/vol1/data/y"}})
	partsJSON := string(mustJSON(t, parts))
	if strings.Contains(partsJSON, "/vol1/data") || !strings.Contains(partsJSON, "x.json") || !strings.Contains(partsJSON, "y") {
		t.Fatalf("MaskAutoScrapeParts 应递归脱敏路径并保留文件名：%s", partsJSON)
	}
}

func coreCopyMap(t *testing.T, in map[string]any) map[string]any {
	t.Helper()
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("复制 map 序列化失败：%v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("复制 map 反序列化失败：%v", err)
	}
	return out
}
