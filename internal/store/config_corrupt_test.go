package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestConfigCorruptStateAndRestore(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	InitPathsForTest()

	valid := []byte(`{"username":"alice","access_token_hash":"hash","music_dirs":[]}`)
	if err := os.WriteFile(ConfigFile(), valid, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := LoadConfig()
	if user := cfg["username"]; user != "alice" {
		t.Fatalf("有效配置读取失败：%v", user)
	}
	lastGood := ConfigFile() + ".lastgood"
	if _, err := os.Stat(lastGood); err != nil {
		t.Fatalf("首次有效读取应写 lastgood 快照：%v", err)
	}

	if err := os.WriteFile(ConfigFile(), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	LoadConfig()
	if !ConfigCorrupt() {
		t.Fatal("损坏配置应进入显式损坏状态")
	}
	backup := ConfigCorruptBackup()
	if backup == "" {
		t.Fatal("损坏配置应留下 .corrupt 备份")
	}
	if _, err := os.Stat(backup); err != nil {
		t.Fatalf("损坏备份不存在：%v", err)
	}

	// 损坏备份本身不是有效 JSON，直接恢复必须拒绝，不能把坏配置写回去。
	if _, err := RestoreConfigBackup("corrupt"); err == nil {
		t.Fatal("无效的 .corrupt 备份不应被直接恢复")
	} else if ae, ok := core.AppErrorOf(err); !ok || ae.Code != "config_restore_invalid_json" {
		t.Fatalf("应返回 config_restore_invalid_json，实际 %#v", err)
	}

	restored, err := RestoreConfigBackup("")
	if err != nil {
		t.Fatalf("从 lastgood 恢复失败：%v", err)
	}
	if filepath.Base(restored) != "config.json.lastgood" {
		t.Fatalf("应优先后最后一份有效快照，实际 %s", restored)
	}
	if ConfigCorrupt() {
		t.Fatal("恢复后应清除损坏状态")
	}
	cfg = LoadConfig()
	if cfg["username"] != "alice" {
		t.Fatalf("恢复后账号未回来：%v", cfg["username"])
	}
}

func TestConfigNullAndEmptyObjectTreatedAsCorrupt(t *testing.T) {
	for name, raw := range map[string]string{"null": "null", "empty object": "{}"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("TRIM_PKGVAR", dir)
			InitPathsForTest()

			valid := []byte(`{"username":"alice","access_token_hash":"hash","music_dirs":[]}`)
			if err := os.WriteFile(ConfigFile(), valid, 0o600); err != nil {
				t.Fatal(err)
			}
			LoadConfig()
			lastGood := ConfigFile() + ".lastgood"
			if _, err := os.Stat(lastGood); err != nil {
				t.Fatalf("有效读取应写 lastgood：%v", err)
			}
			if err := os.WriteFile(ConfigFile(), []byte(raw), 0o600); err != nil {
				t.Fatal(err)
			}
			LoadConfig()
			if !ConfigCorrupt() {
				t.Fatalf("%s 应按损坏配置保护", raw)
			}
			if ConfigCorruptBackup() == "" {
				t.Fatalf("%s 应留下损坏备份", raw)
			}
			last, err := os.ReadFile(lastGood)
			if err != nil || string(last) != string(valid) {
				t.Fatalf("lastgood 不应被 %s 覆盖：%s err=%v", raw, last, err)
			}
			if _, err := RestoreConfigBackup(""); err != nil {
				t.Fatalf("从 lastgood 恢复失败：%v", err)
			}
			if got := LoadConfig()["username"]; got != "alice" {
				t.Fatalf("恢复后账号丢失：%v", got)
			}
		})
	}
}

func TestInvalidOrganizeTemplateKeepsPreviousValue(t *testing.T) {
	o := Obj{"template": "{artist}/{title}"}
	patchOrganizeBasics(Obj{"template": "../outside"}, o)
	if o["template"] != "{artist}/{title}" {
		t.Fatalf("非法模板应保留旧值：%v", o["template"])
	}
	patchOrganizeBasics(Obj{"template": "  {album}/{title}  "}, o)
	if o["template"] != "{album}/{title}" {
		t.Fatalf("合法模板应更新并去空白：%v", o["template"])
	}
}

// 保存新密码/新目录后必须同步刷新 .lastgood，损坏恢复不能退回启动时的旧配置。
func TestSaveConfigRefreshesLastGoodSnapshot(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	InitPathsForTest()

	cfg := LoadConfig()
	cfg["username"] = "alice"
	SetPassword(cfg, "newpass1")
	musicDir := filepath.Join(t.TempDir(), "music", "new")
	cfg["music_dirs"] = []string{musicDir}
	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("保存配置失败：%v", err)
	}

	if err := os.WriteFile(ConfigFile(), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	LoadConfig()
	if !ConfigCorrupt() {
		t.Fatal("测试前置：配置应处于损坏状态")
	}
	restored, err := RestoreConfigBackup("")
	if err != nil {
		t.Fatalf("从 lastgood 恢复失败：%v", err)
	}
	if filepath.Base(restored) != "config.json.lastgood" {
		t.Fatalf("应恢复自最新 lastgood，实际 %s", restored)
	}
	got := LoadConfig()
	if core.CfgStr(got, "username") != "alice" {
		t.Fatalf("恢复后账号不对：%q", core.CfgStr(got, "username"))
	}
	if !PasswordOK(got, "newpass1") || PasswordOK(got, "oldpass1") {
		t.Fatal("恢复后应保留最新密码而不是旧密码")
	}
	dirs := core.ParseStringList(got["music_dirs"])
	if len(dirs) != 1 || dirs[0] != filepath.Clean(musicDir) {
		t.Fatalf("恢复后应保留最新目录配置：%v", dirs)
	}
}

// 默认恢复源 .lastgood 非空但已损坏时，应自动尝试可能已手工修复的 .corrupt。
func TestRestoreConfigFallsBackToRepairedCorruptWhenLastGoodInvalid(t *testing.T) {
	for name, source := range map[string]string{"default": "", "explicit lastgood": "lastgood"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("TRIM_PKGVAR", dir)
			InitPathsForTest()

			valid := []byte(`{"username":"alice","access_token_hash":"hash","music_dirs":[]}`)
			if err := os.WriteFile(ConfigFile(), valid, 0o600); err != nil {
				t.Fatal(err)
			}
			LoadConfig()
			if err := os.WriteFile(ConfigFile(), []byte("{broken"), 0o600); err != nil {
				t.Fatal(err)
			}
			LoadConfig()
			backup := ConfigCorruptBackup()
			if backup == "" {
				t.Fatal("测试前置：应生成损坏备份")
			}
			repaired := []byte(`{"username":"bob","access_token_hash":"repaired-hash"}`)
			if err := os.WriteFile(backup, repaired, 0o600); err != nil {
				t.Fatal(err)
			}
			lastGood := ConfigFile() + ".lastgood"
			if err := os.WriteFile(lastGood, []byte("{broken"), 0o600); err != nil {
				t.Fatal(err)
			}

			restored, err := RestoreConfigBackup(source)
			if err != nil {
				t.Fatalf("lastgood 损坏时应回退到修复后的 .corrupt：%v", err)
			}
			if restored != backup {
				t.Fatalf("应从 .corrupt 恢复，实际来源 %s", restored)
			}
			if ConfigCorrupt() || ConfigCorruptBackup() != "" {
				t.Fatal("恢复后应清除损坏状态与备份登记")
			}
			gotLastGood, err := os.ReadFile(lastGood)
			if err != nil {
				t.Fatalf("恢复后应刷新 lastgood：%v", err)
			}
			if string(gotLastGood) != string(repaired) {
				t.Fatalf("恢复后 lastgood 应为修复内容：%s", gotLastGood)
			}
			if got := core.CfgStr(LoadConfig(), "username"); got != "bob" {
				t.Fatalf("恢复后账号应为 bob，实际 %q", got)
			}
		})
	}
}

// .lastgood 与 .corrupt 都不可用时，默认恢复应报告损坏备份的 JSON 错误。
func TestRestoreConfigReportsInvalidWhenLastGoodAndCorruptInvalid(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	InitPathsForTest()

	if err := os.WriteFile(ConfigFile(), []byte(`{"username":"alice"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	LoadConfig()
	if err := os.WriteFile(ConfigFile(), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	LoadConfig()
	backup := ConfigCorruptBackup()
	if backup == "" {
		t.Fatal("测试前置：应生成损坏备份")
	}
	lastGood := ConfigFile() + ".lastgood"
	if err := os.WriteFile(lastGood, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := RestoreConfigBackup("")
	if err == nil {
		t.Fatal("两个恢复源都损坏时应拒绝恢复")
	}
	ae, ok := core.AppErrorOf(err)
	if !ok || ae.Code != "config_restore_invalid_json" || ae.Params["file"] != filepath.Base(backup) {
		t.Fatalf("应返回 .corrupt 的 config_restore_invalid_json，实际 %#v", err)
	}
	if !ConfigCorrupt() {
		t.Fatal("恢复失败后应保持损坏状态")
	}
}

// 首次读盘快照写失败后不能永久占位，下一次重新读盘应再次尝试写 .lastgood。
func TestConfigSnapshotRetriesAfterInitialWriteFailure(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	InitPathsForTest()

	valid := []byte(`{"username":"alice","access_token_hash":"hash","music_dirs":[]}`)
	if err := os.WriteFile(ConfigFile(), valid, 0o600); err != nil {
		t.Fatal(err)
	}
	lastGood := ConfigFile() + ".lastgood"
	if err := os.Mkdir(lastGood, 0o700); err != nil {
		t.Fatal(err)
	}
	if cfg := LoadConfig(); cfg["username"] != "alice" {
		t.Fatalf("快照写失败不应影响配置读取：%v", cfg["username"])
	}
	if st, err := os.Stat(lastGood); err != nil || !st.IsDir() {
		t.Fatalf("测试前置：首次快照应因目标为目录而失败：%v", err)
	}

	if err := os.Remove(lastGood); err != nil {
		t.Fatal(err)
	}
	resetConfigCache()
	if cfg := LoadConfig(); cfg["username"] != "alice" {
		t.Fatalf("重试读取配置失败：%v", cfg["username"])
	}
	got, err := os.ReadFile(lastGood)
	if err != nil {
		t.Fatalf("快照失败后下一次读盘应重试并写出 lastgood：%v", err)
	}
	if string(got) != string(valid) {
		t.Fatalf("重试写出的 lastgood 内容不一致：%s", got)
	}
}

// 管理员手工把 config.json 修成合法配置后，下一次读取应解除损坏保护并允许保存。
func TestManualRepairClearsConfigCorruptState(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	InitPathsForTest()
	if err := os.WriteFile(ConfigFile(), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	LoadConfig()
	if !ConfigCorrupt() {
		t.Fatal("测试前置：应进入损坏状态")
	}
	repaired := []byte(`{"username":"bob","access_token_hash":"repaired-hash","music_dirs":[]}`)
	if err := os.WriteFile(ConfigFile(), repaired, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := LoadConfig()
	if ConfigCorrupt() || ConfigCorruptBackup() != "" {
		t.Fatal("手工修复后重新读到有效配置应解除损坏状态")
	}
	if cfg["username"] != "bob" {
		t.Fatalf("应读出手工修复的配置，实际 %v", cfg["username"])
	}
	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("解除损坏保护后应允许保存配置：%v", err)
	}
}

// 从手工修复好的 .corrupt 备份恢复后，也要把 .lastgood 刷新为新内容。
func TestRestoreFromCorruptRefreshesLastGood(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	InitPathsForTest()

	cfg := LoadConfig()
	cfg["username"] = "alice"
	SetPassword(cfg, "oldpass1")
	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("保存配置失败：%v", err)
	}
	if err := os.WriteFile(ConfigFile(), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	LoadConfig()
	backup := ConfigCorruptBackup()
	if backup == "" {
		t.Fatal("应生成损坏备份")
	}
	repaired := []byte(`{"username":"bob","access_token_hash":"repaired-hash"}`)
	if err := os.WriteFile(backup, repaired, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreConfigBackup("corrupt"); err != nil {
		t.Fatalf("从修复后的损坏备份恢复失败：%v", err)
	}
	lastGood, err := os.ReadFile(ConfigFile() + ".lastgood")
	if err != nil {
		t.Fatalf("读取 lastgood 失败：%v", err)
	}
	if string(lastGood) != string(repaired) {
		t.Fatalf("恢复后 lastgood 应刷新为修复内容：%s", lastGood)
	}
}
