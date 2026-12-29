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

func TestConfigSnapshotFieldsFollowSavedConfig(t *testing.T) {
	setupConfigDir(t)
	if err := SaveConfig(Obj{
		"username":             "alice",
		"access_token":         "tok",
		"must_change_password": true,
		"watch":                Obj{"enabled": true},
	}); err != nil {
		t.Fatal(err)
	}
	snap := LoadConfigSnapshot()
	if !AuthEnabled() || snap.Username != "alice" {
		t.Fatalf("快照读取缓存失败：auth=%v user=%q", AuthEnabled(), snap.Username)
	}
	if !ConfigMustChangePassword() || !snap.MustChangePassword {
		t.Fatal("must_change_password 应为 true")
	}
	if err := SaveConfig(Obj{"access_token": "", "must_change_password": false}); err != nil {
		t.Fatal(err)
	}
	snap = LoadConfigSnapshot()
	if AuthEnabled() || ConfigMustChangePassword() || snap.MustChangePassword {
		t.Fatalf("保存后快照未生效：auth=%v must=%v", AuthEnabled(), snap.MustChangePassword)
	}
}

func TestConfigSnapshotSliceFieldsFollowSavedConfig(t *testing.T) {
	setupConfigDir(t)
	if err := SaveConfig(Obj{"gateway_admins": []interface{}{"alice", "bob"}, "music_dirs": []interface{}{"/music"}}); err != nil {
		t.Fatal(err)
	}
	snap := LoadConfigSnapshot()
	if got := snap.GatewayAdmins; len(got) != 2 || got[0] != "alice" || got[1] != "bob" {
		t.Fatalf("读取网关白名单失败：%v", got)
	}
	if got := snap.MusicDirs; len(got) != 1 || got[0] != "/music" {
		t.Fatalf("读取音乐目录失败：%v", got)
	}
	if err := SaveConfig(Obj{"gateway_admins": []interface{}{"carol"}}); err != nil {
		t.Fatal(err)
	}
	if got := LoadConfigSnapshot().GatewayAdmins; len(got) != 1 || got[0] != "carol" {
		t.Fatalf("保存后快照切片未刷新：%v", got)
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

func TestConfigSnapshotStoreOwnedDefaults(t *testing.T) {
	cfg := ConfigFromObj(Obj{})
	if !cfg.ArtistAliasSeed || cfg.Jobs.MaxParallel != 3 || cfg.AutoScrape.MaxBatch != 200 {
		t.Fatalf("store 自身默认值错误：seed=%v jobs=%d batch=%d",
			cfg.ArtistAliasSeed, cfg.Jobs.MaxParallel, cfg.AutoScrape.MaxBatch)
	}
	explicit := ConfigFromObj(Obj{
		"artist_alias_seed": false,
		"jobs":              Obj{"max_parallel": float64(0)},
		"auto_scrape":       Obj{"max_batch": float64(0)},
	})
	if explicit.ArtistAliasSeed || explicit.Jobs.MaxParallel != 0 || explicit.AutoScrape.MaxBatch != 0 {
		t.Fatalf("显式值不应被默认值覆盖：seed=%v jobs=%d batch=%d",
			explicit.ArtistAliasSeed, explicit.Jobs.MaxParallel, explicit.AutoScrape.MaxBatch)
	}
	nonNumeric := ConfigFromObj(Obj{
		"jobs":        Obj{"max_parallel": "5"},
		"auto_scrape": Obj{"max_batch": "x"},
	})
	if nonNumeric.Jobs.MaxParallel != 3 || nonNumeric.AutoScrape.MaxBatch != 200 {
		t.Fatalf("非数字应回退默认值：jobs=%d batch=%d",
			nonNumeric.Jobs.MaxParallel, nonNumeric.AutoScrape.MaxBatch)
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
