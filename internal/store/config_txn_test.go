package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

const (
	configTxnOldJSON = `{"username":"alice","access_token_hash":"hash","music_dirs":[]}`
	configTxnNewJSON = `{"username":"bob","access_token_hash":"hash2","music_dirs":["/music/new"]}`
)

func setupConfigTxnTest(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	InitPathsForTest()
	return dir
}

func seedOldConfigForTxn(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(ConfigFile(), []byte(configTxnOldJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := core.CfgStr(LoadConfig(), "username"); got != "alice" {
		t.Fatalf("初始化旧配置失败：%q", got)
	}
	if _, err := os.Stat(ConfigFile() + ".lastgood"); err != nil {
		t.Fatalf("初始化旧快照失败：%v", err)
	}
	resetConfigCache()
}

func configTxnFixture() configTxn {
	cfg := []byte(configTxnNewJSON)
	return configTxn{
		Version:        configTxnVersion,
		Generation:     time.Now().UnixNano(),
		ConfigSHA256:   sha256Hex(cfg),
		LastgoodSHA256: sha256Hex(cfg),
		Config:         cfg,
		Lastgood:       cfg,
	}
}

func configTxnJSON(t *testing.T, tx configTxn) []byte {
	t.Helper()
	raw, err := json.Marshal(tx)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestSaveConfigCommitsPairAndRemovesJournal(t *testing.T) {
	setupConfigTxnTest(t)
	cfg := LoadConfig()
	cfg["username"] = "alice"
	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("保存配置失败：%v", err)
	}
	txnPath := ConfigFile() + ".txn"
	if _, err := os.Stat(txnPath); !os.IsNotExist(err) {
		t.Fatalf("保存成功后不应残留事务文件：%v", err)
	}
	cfgBytes, err := os.ReadFile(ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	lastBytes, err := os.ReadFile(ConfigFile() + ".lastgood")
	if err != nil {
		t.Fatal(err)
	}
	if string(cfgBytes) != string(lastBytes) {
		t.Fatalf("config 与 lastgood 内容应一致：%s vs %s", cfgBytes, lastBytes)
	}
	if got := core.CfgStr(LoadConfig(), "username"); got != "alice" {
		t.Fatalf("保存后配置不对：%q", got)
	}
}

func TestConfigTxnFileFormatAndPermissions(t *testing.T) {
	dir := setupConfigTxnTest(t)
	txnPath := filepath.Join(dir, "config.json.txn")
	cfg := []byte(configTxnNewJSON)
	if err := writeConfigTxnFile(txnPath, cfg, cfg); err != nil {
		t.Fatalf("写事务文件失败：%v", err)
	}
	st, err := os.Stat(txnPath)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("事务文件权限应为 0600，实际 %o", st.Mode().Perm())
	}
	raw, err := os.ReadFile(txnPath)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := decodeConfigTxn(raw)
	if err != nil {
		t.Fatalf("事务文件应可解析：%v", err)
	}
	if tx.Version != configTxnVersion || tx.Generation <= 0 {
		t.Fatalf("事务版本/generation 异常：%+v", tx)
	}
	if tx.ConfigSHA256 != sha256Hex(cfg) || tx.LastgoodSHA256 != sha256Hex(cfg) {
		t.Fatalf("事务哈希异常：%+v", tx)
	}
	if string(tx.Config) != string(cfg) || string(tx.Lastgood) != string(cfg) {
		t.Fatalf("事务内容异常：%s / %s", tx.Config, tx.Lastgood)
	}
}

func TestConfigTxnReplayCompletesPartialPair(t *testing.T) {
	cases := []struct {
		name        string
		writeConfig bool
		writeGood   bool
	}{
		{"仅事务文件", false, false},
		{"config 已写 lastgood 未写", true, false},
		{"两份已写事务未删", true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupConfigTxnTest(t)
			seedOldConfigForTxn(t)
			newB := []byte(configTxnNewJSON)
			txnPath := ConfigFile() + ".txn"
			if err := writeConfigTxnFile(txnPath, newB, newB); err != nil {
				t.Fatal(err)
			}
			if tc.writeConfig {
				if err := AtomicWriteMode(ConfigFile(), string(newB), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if tc.writeGood {
				if err := AtomicWriteMode(ConfigFile()+".lastgood", string(newB), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			resetConfigCache()
			cfg := LoadConfig()
			if ConfigReadFailed() || ConfigCorrupt() {
				t.Fatalf("重放不应进入保护状态：read=%v corrupt=%v", ConfigReadFailed(), ConfigCorrupt())
			}
			if got := core.CfgStr(cfg, "username"); got != "bob" {
				t.Fatalf("重放后应读到新配置 bob，实际 %q", got)
			}
			if _, err := os.Stat(txnPath); !os.IsNotExist(err) {
				t.Fatalf("重放成功后应删除事务文件：%v", err)
			}
			for _, p := range []string{ConfigFile(), ConfigFile() + ".lastgood"} {
				got, err := os.ReadFile(p)
				if err != nil || string(got) != string(newB) {
					t.Fatalf("重放后文件内容不对：%s err=%v got=%s", p, err, got)
				}
			}
		})
	}
}

func TestConfigTxnCorruptionBlocksWritesWithoutOverwriting(t *testing.T) {
	cases := []struct {
		name string
		raw  func() []byte
	}{
		{"非法 JSON", func() []byte { return []byte("{broken") }},
		{"版本不支持", func() []byte {
			tx := configTxnFixture()
			tx.Version = 99
			return configTxnJSON(t, tx)
		}},
		{"generation 无效", func() []byte {
			tx := configTxnFixture()
			tx.Generation = 0
			return configTxnJSON(t, tx)
		}},
		{"config 哈希不匹配", func() []byte {
			tx := configTxnFixture()
			tx.ConfigSHA256 = "deadbeef"
			return configTxnJSON(t, tx)
		}},
		{"lastgood 哈希不匹配", func() []byte {
			tx := configTxnFixture()
			tx.LastgoodSHA256 = "deadbeef"
			return configTxnJSON(t, tx)
		}},
		{"配置对象为空", func() []byte {
			empty := []byte("{}")
			tx := configTxnFixture()
			tx.Config = empty
			tx.ConfigSHA256 = sha256Hex(empty)
			return configTxnJSON(t, tx)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupConfigTxnTest(t)
			seedOldConfigForTxn(t)
			oldCfg, _ := os.ReadFile(ConfigFile())
			oldLast, _ := os.ReadFile(ConfigFile() + ".lastgood")
			txnPath := ConfigFile() + ".txn"
			if err := os.WriteFile(txnPath, tc.raw(), 0o600); err != nil {
				t.Fatal(err)
			}
			resetConfigCache()
			cfg := LoadConfig()
			if !ConfigReadFailed() {
				t.Fatal("损坏事务文件应进入读失败保护状态")
			}
			if cfg == nil {
				t.Fatal("保护状态下仍需返回可读兜底配置")
			}
			if _, err := os.Stat(txnPath); err != nil {
				t.Fatalf("损坏事务文件不应被擅自删除：%v", err)
			}
			gotCfg, _ := os.ReadFile(ConfigFile())
			gotLast, _ := os.ReadFile(ConfigFile() + ".lastgood")
			if string(gotCfg) != string(oldCfg) || string(gotLast) != string(oldLast) {
				t.Fatalf("损坏事务不允许覆盖现有配置：cfg=%s last=%s", gotCfg, gotLast)
			}
			err := SaveConfig(Obj{"username": "mallory"})
			if de, ok := core.DetailErrorOf(err); !ok || de.Code != "config_read_failed" {
				t.Fatalf("保护状态下保存应被拒绝，实际 %#v", err)
			}
			if err := os.Remove(txnPath); err != nil {
				t.Fatal(err)
			}
			resetConfigCache()
			if got := core.CfgStr(LoadConfig(), "username"); got != "alice" || ConfigReadFailed() {
				t.Fatalf("移除坏事务后应恢复正常读取：user=%q readFailed=%v", got, ConfigReadFailed())
			}
		})
	}
}

func TestConfigTxnPathIsDirectoryBlocksRead(t *testing.T) {
	setupConfigTxnTest(t)
	seedOldConfigForTxn(t)
	txnPath := ConfigFile() + ".txn"
	if err := os.Mkdir(txnPath, 0o700); err != nil {
		t.Fatal(err)
	}
	resetConfigCache()
	LoadConfig()
	if !ConfigReadFailed() {
		t.Fatal("事务路径是目录时应进入读失败保护状态")
	}
	if err := os.Remove(txnPath); err != nil {
		t.Fatal(err)
	}
	resetConfigCache()
	if got := core.CfgStr(LoadConfig(), "username"); got != "alice" || ConfigReadFailed() {
		t.Fatalf("修复后应恢复：user=%q readFailed=%v", got, ConfigReadFailed())
	}
}

func TestRestoreConfigBackupCommitsPairWithoutJournal(t *testing.T) {
	setupConfigTxnTest(t)
	seedOldConfigForTxn(t)
	if err := os.WriteFile(ConfigFile(), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	resetConfigCache()
	LoadConfig()
	if !ConfigCorrupt() {
		t.Fatal("测试前置：配置应进入损坏状态")
	}
	if _, err := RestoreConfigBackup(""); err != nil {
		t.Fatalf("恢复配置失败：%v", err)
	}
	if _, err := os.Stat(ConfigFile() + ".txn"); !os.IsNotExist(err) {
		t.Fatalf("恢复完成后不应残留事务文件：%v", err)
	}
	cfgBytes, err := os.ReadFile(ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	lastBytes, err := os.ReadFile(ConfigFile() + ".lastgood")
	if err != nil {
		t.Fatal(err)
	}
	if string(cfgBytes) != configTxnOldJSON || string(lastBytes) != configTxnOldJSON {
		t.Fatalf("恢复后两份内容应一致：cfg=%s last=%s", cfgBytes, lastBytes)
	}
}

// 事务已把 config.json 提交成功，但快照补写仍失败（例如 .lastgood 路径不可写）：
// 此时读取当前配置是安全的，不能因为快照问题把整套配置判成读失败而锁死保存。
func TestConfigTxnCommittedConfigReadableWhenSnapshotStillFails(t *testing.T) {
	setupConfigTxnTest(t)
	seedOldConfigForTxn(t)
	lastGood := ConfigFile() + ".lastgood"
	if err := os.Remove(lastGood); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(lastGood, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := LoadConfig()
	cfg["username"] = "bob"
	cfg["access_token_hash"] = "hash2"
	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("保存失败：%v", err)
	}
	if _, err := os.Stat(ConfigFile() + ".txn"); err != nil {
		t.Fatalf("测试前置：应保留事务日志：%v", err)
	}
	resetConfigCache()
	got := LoadConfig()
	if ConfigReadFailed() {
		t.Fatal("config.json 已匹配已提交事务时不应进入读失败状态")
	}
	if core.CfgStr(got, "username") != "bob" {
		t.Fatalf("应读到已提交的新配置 bob，实际 %q", core.CfgStr(got, "username"))
	}
	if _, err := os.Stat(ConfigFile() + ".txn"); err != nil {
		t.Fatalf("快照未补写成功前事务日志应保留：%v", err)
	}
}

func TestSaveConfigKeepsJournalUntilSnapshotReplayed(t *testing.T) {
	setupConfigTxnTest(t)
	seedOldConfigForTxn(t)
	lastGood := ConfigFile() + ".lastgood"
	if err := os.Remove(lastGood); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(lastGood, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := LoadConfig()
	cfg["username"] = "bob"
	cfg["access_token_hash"] = "hash2"
	if err := SaveConfig(cfg); err != nil {
		t.Fatalf("快照写失败应只告警不影响本次保存：%v", err)
	}
	txnPath := ConfigFile() + ".txn"
	if _, err := os.Stat(txnPath); err != nil {
		t.Fatalf("快照未写成时应保留事务日志待重放：%v", err)
	}
	if err := os.Remove(lastGood); err != nil {
		t.Fatal(err)
	}
	resetConfigCache()
	got := LoadConfig()
	if ConfigReadFailed() {
		t.Fatal("快照路径修复后重放不应失败")
	}
	if core.CfgStr(got, "username") != "bob" {
		t.Fatalf("重放后应读到新配置：%q", core.CfgStr(got, "username"))
	}
	if _, err := os.Stat(txnPath); !os.IsNotExist(err) {
		t.Fatalf("重放成功后事务文件应删除：%v", err)
	}
	cfgBytes, err := os.ReadFile(ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	lastBytes, err := os.ReadFile(lastGood)
	if err != nil {
		t.Fatal(err)
	}
	if string(lastBytes) != string(cfgBytes) {
		t.Fatalf("重放补写的 lastgood 应与 config 一致：%s vs %s", lastBytes, cfgBytes)
	}
	var parsed Obj
	if err := json.Unmarshal(lastBytes, &parsed); err != nil {
		t.Fatal(err)
	}
	if core.CfgStr(parsed, "username") != "bob" {
		t.Fatalf("重放补写的 lastgood 应包含新配置：%s", lastBytes)
	}
}
