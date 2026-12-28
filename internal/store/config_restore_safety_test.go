package store

import (
	"os"
	"runtime"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestRestoreConfigBackupRejectsUnsafeRootPaths(t *testing.T) {
	for name, body := range map[string]string{
		"music root":      `{"username":"alice","music_dirs":["/"]}`,
		"volume root":     `{"username":"alice","music_dirs":["C:\\"]}`,
		"symlink root":    `{"username":"alice","allowed_symlink_dirs":["/"]}`,
		"nested music ok": `{"username":"bob","music_dirs":["/music/new"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			if name == "volume root" && runtime.GOOS != "windows" {
				t.Skip("Windows 盘符路径只在 Windows 上是卷根")
			}
			dir := t.TempDir()
			t.Setenv("TRIM_PKGVAR", dir)
			InitPathsForTest()
			lastGood := ConfigFile() + ".lastgood"
			if err := os.WriteFile(lastGood, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := RestoreConfigBackup("lastgood")
			if name == "nested music ok" {
				if err != nil {
					t.Fatalf("普通音乐目录不应被恢复校验误拒：%v", err)
				}
				return
			}
			ae, ok := core.AppErrorOf(err)
			if !ok || ae.Code != "config_restore_unsafe_path" {
				t.Fatalf("应拒绝非法根路径，实际 err=%v", err)
			}
			if _, statErr := os.Stat(ConfigFile()); statErr == nil {
				t.Fatal("被拒绝的恢复源不应写回 config.json")
			}
		})
	}
}
