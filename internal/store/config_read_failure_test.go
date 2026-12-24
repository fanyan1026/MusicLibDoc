package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// 配置可 stat 但读不出来时，绝不能当成首次启动去重建管理员/设置码/覆盖原文件。
func TestConfigReadFailureBlocksInitialSetupAndSave(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	InitPathsForTest()

	// 目录可读可写，但 config.json 位置是一个目录：os.ReadFile 返回非 NotExist 错误。
	if err := os.Mkdir(ConfigFile(), 0o700); err != nil {
		t.Fatal(err)
	}

	pw, created := EnsureInitialAuth()
	if pw != "" || created {
		t.Fatalf("配置文件读失败时绝不能重建管理员：%q %v", pw, created)
	}
	if !ConfigReadFailed() {
		t.Fatal("应记录 configReadFailed 状态")
	}
	if _, err := os.Stat(InitialPasswordPath()); !os.IsNotExist(err) {
		t.Fatalf("不应写出初始密码文件：%v", err)
	}

	EnsureSetupCode()
	if _, err := os.Stat(SetupCodePath()); !os.IsNotExist(err) {
		t.Fatalf("读失败时不应生成设置码文件：%v", err)
	}

	cfg := LoadConfig()
	if cfg == nil {
		t.Fatal("读失败时仍应返回可用的默认配置供只读兜底")
	}
	err := SaveConfig(Obj{"username": "attacker"})
	if err == nil {
		t.Fatal("读失败状态下 SaveConfig 必须拒绝写回")
	}
	if de, ok := core.DetailErrorOf(err); !ok || de.Code != "config_read_failed" {
		t.Fatalf("应返回 config_read_failed，实际 %#v", err)
	}

	called := false
	err = UpdateConfig(func(c map[string]any) error {
		called = true
		c["username"] = "attacker"
		return nil
	})
	if err == nil || called {
		t.Fatalf("读失败状态下 UpdateConfig 应在执行回调前拒绝：err=%v called=%v", err, called)
	}

	fi, statErr := os.Stat(ConfigFile())
	if statErr != nil || !fi.IsDir() {
		t.Fatalf("原配置路径不能被覆盖成普通文件：%v %v", fi, statErr)
	}
}

// 已有有效缓存时读失败应沿用上一份有效配置，且修复可读后能自动清除失败状态。
func TestConfigReadFailureKeepsLastGoodCacheThenRecovers(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	InitPathsForTest()

	valid := []byte(`{"username":"alice","access_token_hash":"hash","music_dirs":["/music"]}`)
	if err := os.WriteFile(ConfigFile(), valid, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := core.CfgStr(LoadConfig(), "username"); got != "alice" {
		t.Fatalf("首次读取失败：%q", got)
	}

	if err := os.Remove(ConfigFile()); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(ConfigFile(), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := LoadConfig()
	if !ConfigReadFailed() {
		t.Fatal("应进入 configReadFailed 状态")
	}
	if got := core.CfgStr(cfg, "username"); got != "alice" {
		t.Fatalf("读失败时应返回上一次有效缓存 alice，实际 %q", got)
	}
	if got := core.CfgStr(cfg, "access_token_hash"); got != "hash" {
		t.Fatalf("缓存中的管理员凭据不能丢：%q", got)
	}

	// 修复：移走目录并写回有效配置；下一次 LoadConfig 必须绕过缓存短路重读并恢复。
	if err := os.Remove(ConfigFile()); err != nil {
		t.Fatal(err)
	}
	fixed := []byte(`{"username":"bob","access_token_hash":"hash2"}`)
	if err := os.WriteFile(ConfigFile(), fixed, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg = LoadConfig()
	if ConfigReadFailed() {
		t.Fatal("配置文件恢复可读后应清除 configReadFailed")
	}
	if got := core.CfgStr(cfg, "username"); got != "bob" {
		t.Fatalf("恢复后应读到新配置 bob，实际 %q", got)
	}
	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("恢复后应允许保存：%v", err)
	}
	// 保存生成的新 .lastgood 同目录，读取验证无残留临时文件干涉。
	if _, err := os.Stat(filepath.Join(dir, "config.json.lastgood")); err != nil {
		t.Fatalf("lastgood 快照应存在：%v", err)
	}
}
