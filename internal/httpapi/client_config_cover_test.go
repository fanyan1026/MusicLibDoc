package httpapi

// 一批被 httpapi 里各 handler 共用、但自己从没被测过的「配置/身份/视图」辅助：
// configForClient 脱敏漏一个键就是把口令发给前端；TrustedProxy 判错就是
// 任意来源都能伪造 X-Forwarded-For 绕过限流；viewerAlbums 漏删 dir 就是把
// 完整路径透给访客。这些都是纯函数，直接断言比走 HTTP 更准。

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// configForClient 必须摘掉口令/哈希，并把「是否已设置」以一 set 后缀回传；
// 同时不能改动传入的 cfg（它可能是内存里的权威副本）。
func TestConfigForClientStripsSecrets(t *testing.T) {
	httpapiEnv(t)
	cfg := store.LoadConfig()
	cfg["access_token"] = "明文口令"
	cfg["access_token_hash"] = "哈希"
	cfg["setup_code_hash"] = "设置码哈希"
	cfg["notify"] = map[string]any{"email_user": "a@b.c", "email_pass": "邮箱口令", "wecom_webhook": "https://hook"}
	cfg["cookies"] = map[string]any{"netease": "MUSIC_U=abc", "qq": ""}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}

	got := configForClient(cfg)
	for _, k := range []string{"access_token", "access_token_hash", "setup_code_hash"} {
		if _, ok := got[k]; ok {
			t.Fatalf("%s 不该下发给前端：%#v", k, got[k])
		}
	}
	n, _ := got["notify"].(map[string]any)
	if _, ok := n["email_pass"]; ok {
		t.Fatal("邮箱口令不该下发")
	}
	if n["email_pass_set"] != true {
		t.Fatalf("应回传「已设置」标记：%#v", n)
	}
	if n["email_user"] != "a@b.c" {
		t.Fatalf("非敏感字段不应改变：%#v", n)
	}
	b, _ := json.Marshal(got)
	for _, secret := range []string{"邮箱口令", "MUSIC_U=abc", "明文口令", "设置码哈希"} {
		if strings.Contains(string(b), secret) {
			t.Fatalf("响应泄漏凭据 %q：%s", secret, b)
		}
	}
	if n["wecom_webhook_set"] != true {
		t.Fatalf("企业微信 webhook 应回传已设置：%#v", n)
	}
	c, _ := got["cookies"].(map[string]any)
	setFlags, _ := c["set"].(map[string]any)
	if setFlags["netease_set"] != true || setFlags["qq_set"] != false {
		t.Fatalf("Cookie 已设置标记不对：%#v", c)
	}
	lenFlags, _ := c["len"].(map[string]any)
	if core.NumOr(lenFlags["netease"], 0) != 11 {
		t.Fatalf("Cookie 长度不对：%#v", c)
	}
	if _, ok := c["netease"]; ok {
		t.Fatal("Cookie 原值不该下发")
	}
	if _, ok := got["listen_port"]; !ok {
		t.Fatal("应带上当前监听端口")
	}
	// 入参不能被就地改掉（内存里的 cfg 还要继续用）。
	if core.Str(cfg["access_token"]) == "" {
		t.Fatal("ConfigForClient 改动了传入的 cfg")
	}
}

// TrustedProxy：本机回环恒可信；其余按配置的 IP / CIDR 精确匹配，空串与
// 非字符串条目跳过而不是「全部放行」。
func TestTrustedProxy(t *testing.T) {
	httpapiEnv(t)
	cfg := store.LoadConfig()
	cfg["trusted_proxies"] = []interface{}{
		"10.0.0.5",
		"192.168.1.0/24",
		"",
		"  ",
		123,
		"不是IP",
	}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		ip   string
		want bool
	}{
		{"10.0.0.5", true},
		{"192.168.1.77", true},
		{"192.168.2.77", false},
		{"8.8.8.8", false},
		{"127.0.0.1", true},
		{"::1", true},
	}
	for _, c := range cases {
		if got := TrustedProxy(net.ParseIP(c.ip)); got != c.want {
			t.Fatalf("TrustedProxy(%s)=%v，期望 %v", c.ip, got, c.want)
		}
	}
	if TrustedProxy(nil) {
		t.Fatal("nil 来源不能当可信代理")
	}
}

// TrackHasInfo：只有 info 级问题才算「有提示」，warn/error 不算。
func TestTrackHasInfo(t *testing.T) {
	rec := map[string]any{"id": "t1"}
	if TrackHasInfo(codec.TrackFromObj(rec)) {
		t.Fatal("没有问题不该算有提示")
	}
	rec["issues"] = []map[string]any{{"level": "warn", "code": "x"}}
	if TrackHasInfo(codec.TrackFromObj(rec)) {
		t.Fatal("warn 不该算 info")
	}
	rec["issues"] = []map[string]any{{"level": "warn", "code": "x"}, {"level": "info", "code": "y"}}
	if !TrackHasInfo(codec.TrackFromObj(rec)) {
		t.Fatal("有 info 应返回 true")
	}
}

// viewerAlbums 三种形状都要去掉 dir/path；非 Obj 元素原样保留。
func TestViewerAlbumsShapes(t *testing.T) {
	src := map[string]any{"name": "专辑", "dir": "/vol1/音乐/专辑", "path": "/vol1/音乐/专辑/a.flac"}
	withLibraryView(t, map[string]any{
		"albums": []map[string]any{src},
		"artists": []interface{}{
			map[string]any{"id": "ar1", "albums": []interface{}{src, "不是对象"}},
		},
	})
	out := app.New().LibrarySnapshot(true, false)
	if len(out.Albums) != 1 {
		t.Fatalf("数量不对：%+v", out.Albums)
	}
	if out.Albums[0].Dir != "" || out.Albums[0].Path != "" {
		t.Fatalf("访客视图不该带 dir/path：%+v", out.Albums[0])
	}
	if out.Albums[0].Name != "专辑" {
		t.Fatal("其余字段应保留")
	}
	// 入参不能被就地删字段。
	if _, ok := src["dir"]; !ok {
		t.Fatal("viewerAlbum 改动了入参")
	}
	if len(out.Artists) != 1 || len(out.Artists[0].Albums) != 1 {
		t.Fatalf("混合形状里对象应只取可转换项：%+v", out.Artists)
	}
	if out.Artists[0].Albums[0].Dir != "" || out.Artists[0].Albums[0].Path != "" {
		t.Fatal("歌手下的专辑也应脱敏")
	}
}

// currentListenPort：port 文件缺失/非法都回落默认端口，只有合法值才采用。
func TestCurrentListenPort(t *testing.T) {
	httpapiEnv(t)
	p := filepath.Join(store.DataDir(), "port")
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if got := currentListenPort(); got != DefaultListenPort {
		t.Fatalf("缺 port 文件应回落默认：%d", got)
	}
	for _, bad := range []string{"abc", "0", "70000", ""} {
		if err := os.WriteFile(p, []byte(bad), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := currentListenPort(); got != DefaultListenPort {
			t.Fatalf("非法端口 %q 应回落默认：%d", bad, got)
		}
	}
	if err := os.WriteFile(p, []byte(" 9123 \n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := currentListenPort(); got != 9123 {
		t.Fatalf("应读到 9123：%d", got)
	}
}

// /api/config 必须区分当前实际监听端口与已保存端口，并据此提示是否需要重启。
func TestConfigForClientRunningListenPort(t *testing.T) {
	httpapiEnv(t)
	old := runningListenPortValue()
	t.Cleanup(func() { SetRunningListenPort(old) })
	p := filepath.Join(store.DataDir(), "port")
	if err := os.WriteFile(p, []byte("9123"), 0o644); err != nil {
		t.Fatal(err)
	}

	SetRunningListenPort(8899)
	cp := configForClient(store.LoadConfig())
	if cp["listen_port"] != 8899 || cp["listen_port_saved"] != 9123 || cp["listen_port_restart_required"] != true {
		t.Fatalf("运行端口与已保存端口不同应提示重启：port=%v saved=%v restart=%v",
			cp["listen_port"], cp["listen_port_saved"], cp["listen_port_restart_required"])
	}
	if !configRestartRequired() {
		t.Fatal("运行端口与已保存端口不同时 configRestartRequired 应为 true")
	}

	SetRunningListenPort(9123)
	cp = configForClient(store.LoadConfig())
	if cp["listen_port"] != 9123 || cp["listen_port_restart_required"] != false || configRestartRequired() {
		t.Fatalf("运行端口与已保存端口一致时不应提示重启：%v", cp)
	}

	SetRunningListenPort(0)
	cp = configForClient(store.LoadConfig())
	if cp["listen_port"] != 9123 || cp["listen_port_saved"] != 9123 || cp["listen_port_restart_required"] != false {
		t.Fatalf("未记录运行端口时应回落到已保存端口：%v", cp)
	}
}

// 没有 port 文件且未配置端口环境变量时，--port 启动的实际端口就是生效值，
// 不能拿默认 8899 当“已保存端口”误报需要重启；PORT 环境变量要与 resolvePort 一致。
func TestConfigForClientNoSavedPortDoesNotFalseRestart(t *testing.T) {
	httpapiEnv(t)
	old := runningListenPortValue()
	t.Cleanup(func() { SetRunningListenPort(old) })
	t.Setenv("TRIM_SERVICE_PORT", "")
	t.Setenv("PORT", "")
	p := filepath.Join(store.DataDir(), "port")
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}

	SetRunningListenPort(9123)
	cp := configForClient(store.LoadConfig())
	if cp["listen_port"] != 9123 || cp["listen_port_saved"] != 9123 || cp["listen_port_restart_required"] != false || configRestartRequired() {
		t.Fatalf("无明确保存端口时不应提示重启：%v", cp)
	}

	t.Setenv("PORT", "9124")
	if got := currentListenPort(); got != 9124 {
		t.Fatalf("PORT 环境变量应作为已保存端口来源：%d", got)
	}
	SetRunningListenPort(9124)
	if configRestartRequired() {
		t.Fatal("运行端口与 PORT 环境变量一致时不应提示重启")
	}
	SetRunningListenPort(9123)
	if !configRestartRequired() {
		t.Fatal("运行端口与 PORT 环境变量不一致时应提示重启")
	}
}

// organizeCfg：请求体里的 organize 只作为补丁合并，且要过 SanitizeConfigPatch；
// 非法模板（含 ..）就地丢弃，不能写进后续规划使用的 cfg。
func TestOrganizeCfgMergeAndSanitize(t *testing.T) {
	httpapiEnv(t)
	cfg := store.LoadConfig()
	cfg["organize"] = map[string]any{"template": "{专辑}/{曲号} - {歌名}", "out_dir": "/lib"}
	if err := store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}

	// 空 body：直接返回快照派生的整理域配置。
	snap := store.LoadConfigSnapshot()
	base := organizeConfigFromBody(snap, nil)
	if base.Template != "{专辑}/{曲号} - {歌名}" || base.DeleteSource {
		t.Fatalf("空 body 应原样返回：%+v", base)
	}

	// 带 organize 补丁：合法开关合并进来。
	got2 := organizeConfigFromBody(snap, map[string]any{"organize": map[string]any{"delete_source": true}})
	if !got2.DeleteSource || got2.Template != base.Template {
		t.Fatalf("合法字段应合并：%+v", got2)
	}
	// 非法模板（含 ..）不生效——否则规划层会把文件写出库根。
	got3 := organizeConfigFromBody(snap, map[string]any{"organize": map[string]any{"template": "../逃出去/{歌名}"}})
	if got3.Template == "../逃出去/{歌名}" {
		t.Fatalf("含 .. 的模板必须被丢弃：%q", got3.Template)
	}

	// organize 不是对象 / 是空对象：都不改动。
	if got := organizeConfigFromBody(snap, map[string]any{"organize": "字符串"}); got.Template != base.Template || got.DeleteSource {
		t.Fatalf("非对象 organize 应原样返回配置：%+v", got)
	}
	if got := organizeConfigFromBody(snap, map[string]any{"organize": map[string]any{}}); got.Template != base.Template || got.DeleteSource {
		t.Fatalf("空 organize 应原样返回配置：%+v", got)
	}
}

// 管理员配置也必须把代理当只写字段，并丢弃任何未注册的残留 Cookie 明文。
func TestConfigForClientStripsProxyAndUnknownCookies(t *testing.T) {
	cfg := map[string]any{
		"net":     map[string]any{"proxy": "http://user:pass@10.0.0.5:3128", "prefer_ipv4": false},
		"cookies": map[string]any{"netease": "MUSIC_U=secret", "legacy_unknown": "OLD_COOKIE=leak"},
	}
	got := configForClient(cfg)
	net, _ := got["net"].(map[string]any)
	if _, has := net["proxy"]; has {
		t.Fatal("管理员配置不应下发代理明文")
	}
	if net["proxy_set"] != true || net["prefer_ipv4"] != false {
		t.Fatalf("代理只写标记或其它网络字段不对：%#v", net)
	}
	cookies, _ := got["cookies"].(map[string]any)
	if _, has := cookies["legacy_unknown"]; has {
		t.Fatal("未注册的旧 Cookie 键不应回传")
	}
	if _, has := cookies["netease"]; has {
		t.Fatal("已注册 Cookie 不应回传明文")
	}
	flags, _ := cookies["set"].(map[string]any)
	if flags["netease_set"] != true {
		t.Fatalf("已注册 Cookie 标记丢失：%#v", cookies)
	}
	// 入参不能被就地改掉。
	origNet, _ := cfg["net"].(map[string]any)
	if core.Str(origNet["proxy"]) == "" {
		t.Fatal("ConfigForClient 改动了传入的 net.proxy")
	}
	origCookies, _ := cfg["cookies"].(map[string]any)
	if core.Str(origCookies["legacy_unknown"]) == "" {
		t.Fatal("ConfigForClient 改动了传入的 cookies")
	}
}

// 只读访客的任务快照只允许状态字段，日志/结果/路径等敏感信息必须剔除。
func TestViewerJobSnapshotStripsSensitiveFields(t *testing.T) {
	pos := 1
	raw := model.JobSnapshot{
		ID: "j1", Kind: "scan", Status: "running", Progress: 3, Total: 10, Elapsed: 12, QueuePos: &pos,
		Logs:    []model.JobLog{{M: "/vol1/音乐/秘密.flac"}},
		Summary: model.NoteParams{"path": "/vol1/音乐"},
		Events:  []model.JobEvent{{Message: "/vol1/音乐/a.flac"}},
		Message: "扫描 /vol1/音乐", TitleParams: model.NoteParams{"dir": "/vol1/音乐"},
	}
	got := viewerJobSnapshot(raw)
	rawJSON, _ := json.Marshal(got)
	var gotMap map[string]any
	if err := json.Unmarshal(rawJSON, &gotMap); err != nil {
		t.Fatalf("序列化访客快照失败：%v", err)
	}
	for _, k := range []string{"id", "kind", "status", "progress", "total", "elapsed", "queue_pos"} {
		if _, ok := gotMap[k]; !ok {
			t.Fatalf("访客快照缺少非敏感字段 %s：%#v", k, gotMap)
		}
	}
	for _, k := range []string{"logs", "summary", "events", "message", "path", "title_params"} {
		if _, ok := gotMap[k]; ok {
			t.Fatalf("访客快照泄露敏感字段 %s：%#v", k, gotMap)
		}
	}
	if raw.Message == "" || len(raw.Logs) == 0 {
		t.Fatal("viewerJobSnapshot 改动了入参")
	}
	if list := viewerJobList([]model.JobSnapshot{raw}); len(list) != 1 || list[0].ID != "j1" {
		t.Fatalf("批量脱敏结果不对：%#v", list)
	}
	if viewerJobList(nil) != nil {
		t.Fatal("nil 列表应保持 nil")
	}
}
