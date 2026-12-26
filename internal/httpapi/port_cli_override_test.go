package httpapi

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func TestCLIPortOverrideDoesNotReportSavedPortAsPending(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()
	if err := os.WriteFile(filepath.Join(dir, "port"), []byte("8899\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldRunning := runningListenPortValue()
	oldOverride := cliListenPortOverride.Load()
	t.Cleanup(func() {
		SetRunningListenPort(oldRunning)
		SetListenPortCLIOverride(oldOverride)
	})
	SetRunningListenPort(9000)
	// 未显式 --port：port 文件 8899 与运行 9000 不同，仍提示重启生效。
	SetListenPortCLIOverride(false)
	if shown, saved, restart := listenPortView(); shown != 9000 || saved != 8899 || !restart {
		t.Fatalf("未覆盖时端口展示不对：shown=%d saved=%d restart=%v", shown, saved, restart)
	}
	if !configRestartRequired() {
		t.Fatal("未覆盖时运行端口与保存端口不同应提示重启")
	}
	// 显式 --port 9000 覆盖 port 文件：同一启动命令重启仍是 9000，不再误报。
	SetListenPortCLIOverride(true)
	if shown, saved, restart := listenPortView(); shown != 9000 || saved != 9000 || restart {
		t.Fatalf("--port 覆盖时不应把 port 文件旧值当待生效：shown=%d saved=%d restart=%v", shown, saved, restart)
	}
	if configRestartRequired() {
		t.Fatal("--port 覆盖时 configRestartRequired 应为 false")
	}
	cp := configForClient(store.LoadConfig())
	if cp["listen_port"] != 9000 || cp["listen_port_saved"] != 9000 || cp["listen_port_restart_required"] != false {
		t.Fatalf("configForClient 字段不对：%v", cp)
	}
}
