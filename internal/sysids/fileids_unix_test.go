//go:build !windows

package sysids

import (
	"io/fs"
	"os"
	"testing"
	"time"
)

// fakeInfo 模拟一个 Sys() 不是 *syscall.Stat_t 的 FileInfo：
// 内存/网络文件系统之类拿到的实现可能是别的类型，这时必须落回 -1,-1，
// 不能猜一个 0 出来（0 是 root，会让属主诊断凭空成立）。
type fakeInfo struct{}

func (fakeInfo) Name() string       { return "fake" }
func (fakeInfo) Size() int64        { return 0 }
func (fakeInfo) Mode() fs.FileMode  { return 0 }
func (fakeInfo) ModTime() time.Time { return time.Time{} }
func (fakeInfo) IsDir() bool        { return false }
func (fakeInfo) Sys() any           { return struct{}{} }

func TestFileIDsUnknownSys(t *testing.T) {
	uid, gid := FileIDs(fakeInfo{})
	if uid != -1 || gid != -1 {
		t.Fatalf("Sys() 不是 Stat_t 时应返回 -1,-1：%d,%d", uid, gid)
	}
}

// 真文件仍要拿得到真实 uid/gid：上面的兜底不能把正常路径也吞掉。
func TestFileIDsRealStat(t *testing.T) {
	dir := t.TempDir()
	fi, err := os.Stat(dir)
	if err != nil {
		t.Skipf("取不到目录 FileInfo，跳过：%v", err)
	}
	if uid, gid := FileIDs(fi); uid < 0 || gid < 0 {
		t.Fatalf("真实目录应有 uid/gid：%d,%d", uid, gid)
	}
}
