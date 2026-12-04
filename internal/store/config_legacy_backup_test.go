package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// 老版本 config.json 里的 auto_backup / backup_mode 必须在加载时被丢弃，
// 保存后也不能写回，否则前端会看到一个已经不存在的开关。
func TestLoadConfigDropsLegacyBackupKeys(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	InitPathsForTest()
	raw := `{"music_dirs":["/vol1/music"],"auto_backup":true,"backup_mode":"hardlink","username":"admin"}`
	if err := os.MkdirAll(filepath.Dir(configFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(configFile, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := LoadConfig()
	if _, ok := cfg["auto_backup"]; ok {
		t.Fatal("auto_backup 应被丢弃")
	}
	if _, ok := cfg["backup_mode"]; ok {
		t.Fatal("backup_mode 应被丢弃")
	}
	if err := SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(configFile) // #nosec G304 -- 测试用的临时数据目录
	if err != nil {
		t.Fatal(err)
	}
	var saved map[string]interface{}
	if err := json.Unmarshal(b, &saved); err != nil {
		t.Fatal(err)
	}
	if _, ok := saved["auto_backup"]; ok {
		t.Fatal("保存后不应再写回 auto_backup")
	}
}
