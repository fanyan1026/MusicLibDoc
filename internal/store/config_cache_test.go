package store

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/tagio"
)

// 配置缓存必须做到两件事：读到的是副本（调用方就地改不影响下一次读）、
// SaveConfig 之后立刻能看到新值。这是「省掉每秒读盘」不引入陈旧配置的底线。

func setupConfigDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	InitPaths()
	t.Cleanup(resetConfigCache)
	return dir
}

func TestLoadConfigReturnsIsolatedCopy(t *testing.T) {
	setupConfigDir(t)
	if err := SaveConfig(Obj{"scan_workers": 4}); err != nil {
		t.Fatal(err)
	}

	first := LoadConfig()
	if got := core.NumOr(first["scan_workers"], 0); got != 4 {
		t.Fatalf("应该读到刚保存的值，实际 %v", first["scan_workers"])
	}
	// 就地改第一个结果，第二次读不能受影响。
	first["scan_workers"] = 99
	first["music_dirs"] = []interface{}{"改坏了"}
	second := LoadConfig()
	if got := core.NumOr(second["scan_workers"], 0); got != 4 {
		t.Fatalf("缓存被调用方就地改污染了：%v", second["scan_workers"])
	}
	if dirs := MusicDirs(second); len(dirs) != 0 {
		t.Fatalf("嵌套切片也被污染：%v", dirs)
	}

	// 嵌套对象同样要是副本。
	first["net"].(Obj)["proxy"] = "被改了"
	again := LoadConfig()
	if got := core.Str(again["net"].(Obj)["proxy"]); got != "" {
		t.Fatalf("嵌套 map 被污染：%q", got)
	}
}

func TestScalarConfigAccessorsFollowCachedSnapshot(t *testing.T) {
	setupConfigDir(t)
	if err := SaveConfig(Obj{
		"username":             "alice",
		"access_token":         "tok",
		"must_change_password": true,
		"watch":                Obj{"enabled": true},
	}); err != nil {
		t.Fatal(err)
	}
	if !AuthEnabled() || ConfigString("username") != "alice" {
		t.Fatalf("标量访问器读取缓存失败：auth=%v user=%q", AuthEnabled(), ConfigString("username"))
	}
	if !ConfigMustChangePassword() {
		t.Fatal("must_change_password 应为 true")
	}
	if err := SaveConfig(Obj{"access_token": "", "must_change_password": false}); err != nil {
		t.Fatal(err)
	}
	if AuthEnabled() || ConfigMustChangePassword() {
		t.Fatalf("保存后标量访问器未生效：auth=%v must=%v", AuthEnabled(), ConfigMustChangePassword())
	}
	if ConfigString("no_such_key") != "" || ConfigBool("no_such_key") {
		t.Fatal("缺失字段应返回零值")
	}
}

func TestConfigStringListUsesCacheAndReturnsCopy(t *testing.T) {
	setupConfigDir(t)
	if err := SaveConfig(Obj{"gateway_admins": []interface{}{"alice", "bob"}}); err != nil {
		t.Fatal(err)
	}
	got := ConfigStringList("gateway_admins")
	if len(got) != 2 || got[0] != "alice" || got[1] != "bob" {
		t.Fatalf("读取网关白名单失败：%v", got)
	}
	got[0] = "mallory"
	again := ConfigStringList("gateway_admins")
	if len(again) != 2 || again[0] != "alice" {
		t.Fatalf("返回切片污染缓存：%v", again)
	}
	if missing := ConfigStringList("no_such_key"); missing != nil {
		t.Fatalf("缺失字段应返回 nil：%v", missing)
	}
}

// AudioExt 必须返回副本：调用方增删键不能污染包内共享集合，
// 否则一个测试改过之后，扫描/监听的扩展名判断会被悄悄改掉。
func TestAudioExtReturnsIsolatedCopy(t *testing.T) {
	first := AudioExt()
	if !first[".flac"] || !first[".mp3"] {
		t.Fatalf("副本应含常见音频扩展名：%v", first)
	}
	first[".flac"] = false
	first[".hacked"] = true
	delete(first, ".mp3")

	second := AudioExt()
	if !second[".flac"] || !second[".mp3"] {
		t.Fatalf("调用方改动污染了包内共享集合：%v", second)
	}
	if second[".hacked"] {
		t.Fatalf("调用方新增的键泄漏进了包内共享集合：%v", second)
	}
	if !IsAudioExt(".flac") || !IsAudioExt(".mp3") || IsAudioExt(".hacked") {
		t.Fatalf("IsAudioExt 读到了被污染的共享状态：flac=%v mp3=%v hacked=%v",
			IsAudioExt(".flac"), IsAudioExt(".mp3"), IsAudioExt(".hacked"))
	}
}

func TestAudioExtIsDerivedFromTagioCaps(t *testing.T) {
	if got, want := AudioExt(), tagio.ScanExtensions(); !reflect.DeepEqual(got, want) {
		t.Fatalf("audioExt 与 tagio 能力表不一致：got=%v want=%v", got, want)
	}
}

func TestSaveConfigInvalidatesCache(t *testing.T) {
	setupConfigDir(t)
	if err := SaveConfig(Obj{"scan_workers": 2}); err != nil {
		t.Fatal(err)
	}
	if got := core.NumOr(LoadConfig()["scan_workers"], 0); got != 2 {
		t.Fatalf("第一次保存应立刻可见：%v", got)
	}
	if err := SaveConfig(Obj{"scan_workers": 6}); err != nil {
		t.Fatal(err)
	}
	if got := core.NumOr(LoadConfig()["scan_workers"], 0); got != 6 {
		t.Fatalf("第二次保存应作废旧缓存：%v", got)
	}
}

// 外部手工改 config.json：不重启、不显式失效也要能读到新内容（靠 stat 签名发现）。
func TestLoadConfigPicksUpExternalEdit(t *testing.T) {
	dir := setupConfigDir(t)
	if err := SaveConfig(Obj{"scan_workers": 3}); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"scan_workers": 7}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// 把 mtime 往后推：部分文件系统时间戳分辨率粗，同一毫秒内改完可能判成"没变"。
	now := time.Now().Add(time.Second)
	if err := os.Chtimes(cfgPath, now, now); err != nil {
		t.Fatal(err)
	}
	if got := core.NumOr(LoadConfig()["scan_workers"], 0); got != 7 {
		t.Fatalf("外部改动应被读到：%v", got)
	}
}

// 外部用同长度、同 mtime 的新文件原子替换 config.json（新 inode）：
// 仅靠 mtime+size 的签名会误命中旧缓存，必须靠文件身份发现变化。
func TestLoadConfigDetectsSameSizeReplacement(t *testing.T) {
	dir := setupConfigDir(t)
	if err := SaveConfig(Obj{"scan_workers": 3}); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.json")
	if got := core.NumOr(LoadConfig()["scan_workers"], 0); got != 3 {
		t.Fatalf("预热缓存应读到 3，实际 %v", got)
	}
	orig, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	oldText := `"scan_workers": 3`
	newText := `"scan_workers": 7`
	if !strings.Contains(string(orig), oldText) {
		t.Fatalf("测试假设的 JSON 形态变化：%s", orig)
	}
	replaced := strings.Replace(string(orig), oldText, newText, 1)
	if len(replaced) != len(orig) {
		t.Fatalf("替换前后长度应一致：%d -> %d", len(orig), len(replaced))
	}
	tmp := filepath.Join(dir, "config.replaced")
	if err := os.WriteFile(tmp, []byte(replaced), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(tmp, st.ModTime(), st.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, cfgPath); err != nil {
		t.Fatal(err)
	}
	if got := core.NumOr(LoadConfig()["scan_workers"], 0); got != 7 {
		t.Fatalf("同长度同 mtime 的文件替换应使缓存失效，实际仍读到 %v", got)
	}
}

// 重复读取必须稳定（这条只验证缓存不会返回不同内容）。
func TestConfigCacheStableAcrossReads(t *testing.T) {
	setupConfigDir(t)
	if err := SaveConfig(Obj{"scan_workers": 5}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		if got := core.NumOr(LoadConfig()["scan_workers"], 0); got != 5 {
			t.Fatalf("第 %d 次读到了意外值 %v", i, got)
		}
	}
}

// 日志改成常驻句柄 + 缓冲后，WARN/ERROR 必须立刻落盘，SyncLogs 能把剩余刷出去。
func TestLogFallsBackToFileOnWarnAndSync(t *testing.T) {
	setupConfigDir(t)
	Logf("INFO", "缓冲中的一行")
	if b, err := os.ReadFile(logFile); err == nil && strings.Contains(string(b), "缓冲中的一行") {
		t.Fatalf("INFO 行不该立刻落盘，说明缓冲没生效：%q", b)
	}
	Logf("ERROR", "必须立刻可见")
	b, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(b); !strings.Contains(s, "必须立刻可见") || !strings.Contains(s, "缓冲中的一行") {
		t.Fatalf("ERROR 之前的缓冲行应一并落盘，实际：%q", s)
	}
	Logf("INFO", "最后一行")
	SyncLogs()
	b, err = os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "最后一行") {
		t.Fatalf("SyncLogs 之后最后一行应落盘：%q", b)
	}
	closeLogSink()
}

// 级别大小写不该影响行为：小写 warn/error 以前不进立即刷盘分支，进程被强杀就丢。
func TestLogLevelIsCaseInsensitive(t *testing.T) {
	setupConfigDir(t)
	Logf("warn", "小写告警要立刻可见")
	b, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, "小写告警要立刻可见") {
		t.Fatalf("小写 warn 应立刻落盘，实际：%q", s)
	}
	if !strings.Contains(s, "[WARN]") {
		t.Fatalf("级别应统一成大写 WARN，实际：%q", s)
	}
	Logf("  Error  ", "前后空格也要归一")
	b, _ = os.ReadFile(logFile)
	if !strings.Contains(string(b), "[ERROR]") {
		t.Fatalf("级别应去掉空白并转大写，实际：%q", b)
	}
	closeLogSink()
}

func TestCfgIntAtReadsNestedPaths(t *testing.T) {
	cfg := Obj{"cover_cache_max_mb": float64(128), "jobs": map[string]any{"max_parallel": float64(5)}}
	if got := cfgIntAt(cfg, []string{"jobs", "max_parallel"}); got != 5 {
		t.Fatalf("nested int = %d, want 5", got)
	}
	if got := cfgIntAt(cfg, []string{"cover_cache_max_mb"}); got != 128 {
		t.Fatalf("top int = %d, want 128", got)
	}
	if got := cfgIntAt(cfg, []string{"missing", "path"}); got != 0 {
		t.Fatalf("missing path = %d, want 0", got)
	}
	zeroCfg := Obj{"jobs": map[string]any{"max_parallel": float64(0)}}
	if got := cfgIntOr(zeroCfg, []string{"jobs", "max_parallel"}, 3); got != 0 {
		t.Fatalf("explicit zero = %d, want 0", got)
	}
	if got := cfgIntOr(zeroCfg, []string{"jobs", "missing"}, 3); got != 3 {
		t.Fatalf("missing default = %d, want 3", got)
	}
	if got := cfgIntOr(Obj{"jobs": map[string]any{"max_parallel": "5"}}, []string{"jobs", "max_parallel"}, 3); got != 3 {
		t.Fatalf("non-numeric default = %d, want 3", got)
	}
}

func TestConfigFileChangedDetectsExternalEdit(t *testing.T) {
	dir := setupConfigDir(t)
	if err := SaveConfig(Obj{"scan_workers": 3}); err != nil {
		t.Fatal(err)
	}
	_ = LoadConfig() // 填充缓存快照
	if ConfigFileChanged() {
		t.Fatal("刚保存且缓存签名匹配时不应报告配置变化")
	}
	cfgPath := filepath.Join(dir, "config.json")
	if err := os.WriteFile(cfgPath, []byte(`{"scan_workers": 9}`), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(cfgPath, now, now); err != nil {
		t.Fatal(err)
	}
	if !ConfigFileChanged() {
		t.Fatal("外部改写 config.json 后应报告签名变化")
	}
}

func TestNestedNarrowAccessors(t *testing.T) {
	dir := setupConfigDir(t)
	raw := `{"nested":{"text":"value","on":"true","flag":false,"items":["a",{"k":"v"}]}}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = LoadConfig()
	if !ConfigBoolAt("nested", "on") || ConfigStringAt("nested", "text") != "value" {
		t.Fatal("nested scalar accessors mismatch")
	}
	if ConfigBoolOr([]string{"nested", "flag"}, true) {
		t.Fatal("explicit false should override default true")
	}
	if !ConfigBoolOr([]string{"nested", "missing"}, true) || !ConfigBoolOr([]string{"nested", "text"}, true) {
		t.Fatal("missing/non-bool should use default")
	}
	got := ConfigListClonedAt("nested", "items")
	if len(got) != 2 {
		t.Fatalf("cloned list len = %d, want 2", len(got))
	}
	got[1].(map[string]any)["k"] = "changed"
	if again := ConfigListClonedAt("nested", "items"); again[1].(map[string]any)["k"] != "v" {
		t.Fatal("cloned list must not share nested maps with cache")
	}
	if got := ConfigListClonedAt("nested", "missing"); got != nil {
		t.Fatal("missing list should be nil")
	}
}
