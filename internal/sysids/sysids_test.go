package sysids

// 属主信息只用于诊断展示，但取值口径要稳定：拿不到就说拿不到（-1），
// 不能猜 0（0 是 root，会让「文件属主与进程不一致」的判断凭空成立）。

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFileIDsOnRealFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "probe.txt")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatalf("造探针文件失败：%v", err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat 探针文件失败：%v", err)
	}
	uid, gid := FileIDs(fi)
	if uid < -1 || gid < -1 {
		t.Fatalf("属主不该是更小的负数：uid=%d gid=%d", uid, gid)
	}
}

func TestFileIDsNilInfo(t *testing.T) {
	uid, gid := FileIDs(nil)
	if uid != -1 || gid != -1 {
		t.Fatalf("nil FileInfo 应返回 -1,-1：%d,%d", uid, gid)
	}
}

func TestProcessIDsShape(t *testing.T) {
	uid, gid := ProcessIDs()
	if uid < -1 || gid < -1 {
		t.Fatalf("进程属主不该是更小的负数：uid=%d gid=%d", uid, gid)
	}
}
