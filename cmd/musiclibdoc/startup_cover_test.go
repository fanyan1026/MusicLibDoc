package main

// main_lifecycle_test.go 已覆盖启动装配的多数正常分支；这里只补它覆盖不到的
// 三处：listenerError 的错误链、网关 Socket 三条准备失败路径，以及
// albumSongsMeta 在「平台查不到详情」时的 nil 契约。

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// listenerError 要能把底层原因透出去（调用方靠 errors.Is/Unwrap 判断）。
func TestListenerErrorUnwrap(t *testing.T) {
	base := errors.New("端口被占用")
	e := &listenerError{"监听 TCP 端口失败：", base}
	if !strings.HasPrefix(e.Error(), "监听 TCP 端口失败：") || !strings.Contains(e.Error(), "端口被占用") {
		t.Fatalf("Error 文案不对：%s", e.Error())
	}
	if !errors.Is(e, base) {
		t.Fatalf("Unwrap 没透出底层错误：%v", e.Unwrap())
	}
}

// 网关 socket 准备阶段的两条失败：目录建不出来、残留路径不是 socket。
// 失败时必须把已开的 TCP 端口一起释放，并把出错步骤带出去。
func TestOpenListenersSocketFailures(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "我是文件")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err := openListeners("127.0.0.1", 0, filepath.Join(blocker, "app.sock"))
	if err == nil || !strings.Contains(err.Error(), "创建网关 Socket 目录失败") {
		t.Fatalf("目录建不出来应报该步骤：%v", err)
	}

	sock := filepath.Join(dir, "app.sock")
	if err := os.WriteFile(sock, []byte("残留但不是 socket"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err = openListeners("127.0.0.1", 0, sock)
	if err == nil || !strings.Contains(err.Error(), "清理网关 Socket 失败") {
		t.Fatalf("残留文件应报清理失败：%v", err)
	}
	if _, serr := os.Stat(sock); serr != nil {
		t.Fatal("清理失败时不该把用户文件删掉")
	}

	// 路径可用后只剩平台能力问题：支持 unix 监听的平台返回网关监听器，
	// Windows 之类的平台报「监听网关 Socket 失败」。
	fresh := filepath.Join(dir, "sub", "app.sock")
	tcpLn, gwLn, err := openListeners("127.0.0.1", 0, fresh)
	if err != nil {
		if !strings.Contains(err.Error(), "监听网关 Socket 失败") {
			t.Fatalf("不支持的平台应报监听失败：%v", err)
		}
		return
	}
	defer tcpLn.Close()
	defer gwLn.Close()
	if _, serr := os.Stat(fresh); serr != nil {
		t.Fatalf("成功时 socket 文件应存在：%v", serr)
	}
}

// albumSongsMeta：平台没有详情时必须返回 nil（调用方据此跳过槽位对齐），
// 不能返回空切片让下游以为「有详情但没有曲目」。
func TestAlbumSongsMetaNilWithoutDetail(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	if got := albumSongsMeta(provider.NewRuntime(store.ConfigFromObj(map[string]any{})), "未知平台", "12345"); got != nil {
		t.Fatalf("没有详情应返回 nil：%#v", got)
	}

	// 真连不上平台时也必须落到 nil，而不是把错误当详情传出。
	if got := albumSongsMeta(provider.NewRuntime(store.ConfigFromObj(store.LoadConfig())), "qq", ""); got != nil {
		t.Fatalf("空专辑 id 应返回 nil：%#v", got)
	}
}

var _ = net.Listen
