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
