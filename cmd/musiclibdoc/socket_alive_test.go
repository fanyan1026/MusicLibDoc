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

func TestRemoveStaleSocketRemovesClosedUnixSocket(t *testing.T) {
	sock := shortSockPath(t)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Skipf("平台不支持 Unix Socket：%v", err)
	}
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	if err := removeStaleSocket(sock); err != nil {
		t.Fatalf("已关闭的残留 Socket 应清理成功：%v", err)
	}
	if _, err := os.Lstat(sock); !os.IsNotExist(err) {
		t.Fatalf("残留 Socket 应被删除：%v", err)
	}
}
