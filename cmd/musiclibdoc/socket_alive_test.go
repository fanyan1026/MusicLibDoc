package main

// 网关 Socket 探活：路径不存在时必须是「连不上 + 报错」，不能被当成
// 「有人监听」而拒绝清理残留 socket。

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestSocketAliveMissingPath(t *testing.T) {
	alive, err := socketAlive(filepath.Join(t.TempDir(), "nope.sock"))
	if alive {
		t.Fatalf("不存在的 socket 不该判为存活")
	}
	if err == nil {
		t.Fatalf("连不上时应带出错误")
	}
}

func TestSocketAliveClosedServer(t *testing.T) {
	// 建一个 Unix Socket 后立刻关掉：探活应回到 false（或平台不支持时带错），
	// 关键是绝不能返回 true。
	sock := filepath.Join(t.TempDir(), "closed.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Skipf("平台不支持 Unix Socket：%v", err)
	}
	_ = ln.Close()
	alive, _ := socketAlive(sock)
	if alive {
		t.Fatalf("已关闭的 socket 不该判为存活")
	}
}

func TestRemoveStaleSocketRefusesUnknownDialError(t *testing.T) {
	sock := shortSockPath(t)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Skipf("平台不支持 Unix Socket：%v", err)
	}
	defer ln.Close()
	probeErr := errors.New("dial timeout")
	if err := removeStaleSocketWithProbe(sock, func(string) (bool, error) {
		return false, probeErr
	}); err == nil {
		t.Fatal("探活出现非 ECONNREFUSED 错误时不得删除 Socket")
	}
	if _, err := os.Lstat(sock); err != nil {
		t.Fatalf("拨号不确定时 Socket 文件应保留：%v", err)
	}
}

func TestRemoveStaleSocketRefusesLiveListener(t *testing.T) {
	sock := shortSockPath(t)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Skipf("平台不支持 Unix Socket：%v", err)
	}
	defer ln.Close()
	if err := removeStaleSocket(sock); err == nil {
		t.Fatal("仍在监听的 Socket 必须拒绝删除")
	}
	if _, err := os.Lstat(sock); err != nil {
		t.Fatalf("活跃 Socket 文件被删除：%v", err)
	}
}

// staleUnixSocket 建一个关闭监听但保留残留 Socket 文件的僵尸端。
// net.Listen 创建的监听器 Close 时默认会 unlink 文件，必须用 ListenUnix +
// SetUnlinkOnClose(false) 才能模拟进程崩溃留下的残留 Socket。
func staleUnixSocket(t *testing.T, sock string) {
	t.Helper()
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: sock, Net: "unix"})
	if err != nil {
		t.Skipf("平台不支持 Unix Socket：%v", err)
	}
	ln.SetUnlinkOnClose(false)
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Lstat(sock); err != nil || st.Mode()&os.ModeSocket == 0 {
		t.Fatalf("未能留下僵尸 Socket 文件：%v", err)
	}
}

func TestRemoveStaleSocketRemovesClosedUnixSocket(t *testing.T) {
	sock := shortSockPath(t)
	staleUnixSocket(t, sock)
	if err := removeStaleSocket(sock); err != nil {
		t.Fatalf("已关闭的残留 Socket 应清理成功：%v", err)
	}
	if _, err := os.Lstat(sock); !os.IsNotExist(err) {
		t.Fatalf("残留 Socket 应被删除：%v", err)
	}
	if entries, err := os.ReadDir(filepath.Dir(sock)); err != nil || len(entries) != 0 {
		t.Fatalf("清理残留 Socket 后不应留下身份锚点或其他文件：%v，%v", entries, err)
	}
}

// 探活期间旧 Socket 被替换成新监听：即使探活返回明确的 ECONNREFUSED，
// 复核发现文件身份变化也必须拒绝删除，且不能调用 remove。
func TestRemoveStaleSocketRefusesReplacementDuringProbe(t *testing.T) {
	sock := shortSockPath(t)
	staleUnixSocket(t, sock)
	var newLn net.Listener
	removeCalled := false
	err := removeStaleSocketWithOps(sock, func(p string) (bool, error) {
		_, derr := socketAlive(p)
		if derr == nil {
			return false, errors.New("测试预置的僵尸 Socket 应拒绝连接")
		}
		if rerr := os.Remove(p); rerr != nil {
			return false, rerr
		}
		ln, lerr := net.Listen("unix", p)
		if lerr != nil {
			return false, lerr
		}
		newLn = ln
		return false, derr
	}, os.Lstat, func(p string) error {
		removeCalled = true
		return os.Remove(p)
	})
	if newLn == nil {
		t.Fatalf("探活钩子未能建立新监听：%v", err)
	}
	defer newLn.Close()
	if err == nil {
		t.Fatal("路径在探活期间被替换为新监听时必须拒绝删除")
	}
	if removeCalled {
		t.Fatal("身份不一致时绝不能调用 remove")
	}
	alive, aerr := socketAlive(sock)
	if !alive {
		t.Fatalf("新建立的活跃监听不得被删除：%v", aerr)
	}
	if entries, derr := os.ReadDir(filepath.Dir(sock)); derr != nil || len(entries) != 1 {
		t.Fatalf("拒绝删除后应只保留新 Socket，不应残留身份锚点：%v，%v", entries, derr)
	}
}

// 探活期间旧 Socket 被替换成普通文件：复核类型不符必须拒绝删除，普通文件原样保留。
func TestRemoveStaleSocketRefusesReplacementByRegularFile(t *testing.T) {
	sock := shortSockPath(t)
	staleUnixSocket(t, sock)
	removeCalled := false
	err := removeStaleSocketWithOps(sock, func(p string) (bool, error) {
		_, derr := socketAlive(p)
		if derr == nil {
			return false, errors.New("测试预置的僵尸 Socket 应拒绝连接")
		}
		if rerr := os.Remove(p); rerr != nil {
			return false, rerr
		}
		if werr := os.WriteFile(p, []byte("replacement"), 0o600); werr != nil {
			return false, werr
		}
		return false, derr
	}, os.Lstat, func(p string) error {
		removeCalled = true
		return os.Remove(p)
	})
	if err == nil {
		t.Fatal("路径在探活期间被替换为普通文件时必须拒绝删除")
	}
	if removeCalled {
		t.Fatal("身份不一致时绝不能调用 remove")
	}
	raw, rerr := os.ReadFile(sock)
	if rerr != nil || string(raw) != "replacement" {
		t.Fatalf("替换后的普通文件不得被删除或改动：%q err=%v", string(raw), rerr)
	}
}
