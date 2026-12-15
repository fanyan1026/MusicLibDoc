package main

// 网关 Socket 探活：路径不存在时必须是「连不上 + 报错」，不能被当成
// 「有人监听」而拒绝清理残留 socket。

import (
	"net"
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
