package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func writeRelativeConfigFile(t *testing.T, raw []byte) {
	t.Helper()
	if err := os.WriteFile(ConfigFile(), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	resetConfigCache()
}

func relativeMigrationBackups(t *testing.T) []string {
	t.Helper()
	matches, err := filepath.Glob(ConfigFile() + legacyRelativeBackupMarker + "*")
	if err != nil {
		t.Fatal(err)
	}
	return matches
}

// 旧相对路径在配置目录下唯一存在时，首次加载应一次性迁移为绝对路径，先备份旧配置
// 再原子保存；music_dirs / allowed_symlink_dirs / organize.root / organize.inbox 共用规则。
func TestLoadConfigMigratesUniqueRelativePathsFromConfigDir(t *testing.T) {
	dir := setupConfigDir(t)
	t.Chdir(t.TempDir())
	music := filepath.Join(dir, "music")
	lib := filepath.Join(dir, "lib")
	inbox := filepath.Join(dir, "inbox")
	ext := filepath.Join(dir, "extlink")
	for _, p := range []string{music, lib, inbox, ext} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	raw := []byte(`{"music_dirs":["music"],"allowed_symlink_dirs":["extlink"],"organize":{"root":"lib","inbox":"inbox"}}`)
	writeRelativeConfigFile(t, raw)

	cfg := LoadConfig()
	if dirs := MusicDirs(cfg); len(dirs) != 1 || dirs[0] != music {
		t.Fatalf("music_dirs 应迁移为绝对路径 %q，实际 %v", music, dirs)
	}
	if dirs := core.ParseStringList(cfg["allowed_symlink_dirs"]); len(dirs) != 1 || dirs[0] != ext {
		t.Fatalf("allowed_symlink_dirs 应迁移为绝对路径 %q，实际 %v", ext, dirs)
	}
	org, ok := cfg["organize"].(Obj)
	if !ok || org["root"] != lib || org["inbox"] != inbox {
		t.Fatalf("organize.root/inbox 应迁移为绝对路径：%+v", cfg["organize"])
	}

	disk, err := os.ReadFile(ConfigFile())
	if err != nil {
		t.Fatal(err)
	}
	var saved Obj
	if err := json.Unmarshal(disk, &saved); err != nil {
		t.Fatalf("迁移后的配置应仍是有效 JSON：%v", err)
	}
	for _, field := range []string{"music_dirs", "allowed_symlink_dirs"} {
		for _, p := range core.ParseStringList(saved[field]) {
			if !filepath.IsAbs(p) {
				t.Fatalf("落盘字段 %s 仍含相对路径：%v", field, saved[field])
			}
		}
	}
	backups := relativeMigrationBackups(t)
	if len(backups) != 1 {
		t.Fatalf("迁移成功后应保留一份旧配置备份，实际 %d：%v", len(backups), backups)
	}
	backupRaw, err := os.ReadFile(backups[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(backupRaw) != string(raw) {
		t.Fatalf("备份必须是迁移前的原始配置：%s", backupRaw)
	}
	lastgood, err := os.ReadFile(ConfigFile() + ".lastgood")
	if err != nil || string(lastgood) != string(disk) {
		t.Fatalf("lastgood 应同步为迁移后的配置：err=%v", err)
	}
	if _, err := os.Stat(ConfigFile() + ".txn"); !os.IsNotExist(err) {
		t.Fatalf("迁移完成后不应残留配置事务文件：%v", err)
	}

	// 再次从磁盘读取已是绝对路径，不得重复迁移或再生成备份。
	resetConfigCache()
	cfg2 := LoadConfig()
	if dirs := MusicDirs(cfg2); len(dirs) != 1 || dirs[0] != music {
		t.Fatalf("二次加载不应改动迁移结果：%v", dirs)
	}
	if again := relativeMigrationBackups(t); len(again) != 1 {
		t.Fatalf("绝对路径配置不应再次迁移生成备份：%v", again)
	}
}

// 配置目录没有对应目录、当前启动目录存在唯一候选时迁移到启动目录下的绝对路径。
func TestLoadConfigMigratesUniqueRelativePathFromWorkingDir(t *testing.T) {
	_ = setupConfigDir(t)
	cwd := t.TempDir()
	t.Chdir(cwd)
	music := filepath.Join(cwd, "cwdmusic")
	if err := os.MkdirAll(music, 0o755); err != nil {
		t.Fatal(err)
	}
	writeRelativeConfigFile(t, []byte(`{"music_dirs":["cwdmusic"]}`))

	cfg := LoadConfig()
	if dirs := MusicDirs(cfg); len(dirs) != 1 || dirs[0] != music {
		t.Fatalf("应迁移到启动目录下的唯一候选 %q，实际 %v", music, dirs)
	}
	if backups := relativeMigrationBackups(t); len(backups) != 1 {
		t.Fatalf("迁移成功后应生成备份，实际 %v", backups)
	}
}

// 多个候选同时存在或都不存在时不猜：保留原值、原文件不变、不生成备份，并返回
// 明确要求手动改为绝对路径的错误；一个字段不确定时整批迁移都不执行。
func TestLoadConfigRelativePathAmbiguousOrMissingKeepsOriginal(t *testing.T) {
	dir := setupConfigDir(t)
	cwd := t.TempDir()
	t.Chdir(cwd)
	for _, base := range []string{dir, cwd} {
		if err := os.MkdirAll(filepath.Join(base, "dup"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "onlyconfig"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Run("ambiguous", func(t *testing.T) {
		raw := []byte(`{"music_dirs":["onlyconfig"],"organize":{"root":"dup"}}`)
		writeRelativeConfigFile(t, raw)
		var parsed Obj
		if err := json.Unmarshal(raw, &parsed); err != nil {
			t.Fatal(err)
		}
		_, _, stale, err := migrateLegacyRelativeConfig(false, ConfigFile(), raw, parsed)
		if stale || err == nil || !strings.Contains(err.Error(), "多个候选") || !strings.Contains(err.Error(), "请手动改为绝对路径") {
			t.Fatalf("歧义候选应返回明确手动改绝对路径错误：stale=%v err=%v", stale, err)
		}
		cfg := LoadConfig()
		if dirs := MusicDirs(cfg); len(dirs) != 1 || dirs[0] != "onlyconfig" {
			t.Fatalf("歧义时所有字段都应保留原值：%v", dirs)
		}
		org, _ := cfg["organize"].(Obj)
		if org["root"] != "dup" {
			t.Fatalf("organize.root 不应被局部迁移：%v", org["root"])
		}
		disk, _ := os.ReadFile(ConfigFile())
		if string(disk) != string(raw) {
			t.Fatalf("歧义时不应改写配置文件：%s", disk)
		}
		if backups := relativeMigrationBackups(t); len(backups) != 0 {
			t.Fatalf("未迁移时不应生成备份：%v", backups)
		}
	})
	t.Run("missing", func(t *testing.T) {
		raw := []byte(`{"music_dirs":["does-not-exist"]}`)
		writeRelativeConfigFile(t, raw)
		var parsed Obj
		if err := json.Unmarshal(raw, &parsed); err != nil {
			t.Fatal(err)
		}
		_, _, stale, err := migrateLegacyRelativeConfig(false, ConfigFile(), raw, parsed)
		if stale || err == nil || !strings.Contains(err.Error(), "不存在有效目录") || !strings.Contains(err.Error(), "请手动改为绝对路径") {
			t.Fatalf("无候选应返回明确手动改绝对路径错误：stale=%v err=%v", stale, err)
		}
		cfg := LoadConfig()
		if dirs := MusicDirs(cfg); len(dirs) != 1 || dirs[0] != "does-not-exist" {
			t.Fatalf("无候选时应保留原值：%v", dirs)
		}
		disk, _ := os.ReadFile(ConfigFile())
		if string(disk) != string(raw) {
			t.Fatalf("无候选时不应改写配置文件：%s", disk)
		}
	})
}
