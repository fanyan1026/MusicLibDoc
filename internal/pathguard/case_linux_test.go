//go:build linux

package pathguard

import (
	"errors"
	"path/filepath"
	"syscall"
	"testing"
)

func TestCaseInsensitiveOnLinux(t *testing.T) {
	dir := t.TempDir()
	if CaseInsensitive(dir) {
		t.Fatal("Linux 本地目录应按大小写敏感处理")
	}
	// 路径不存在时向上找到最近存在的目录再判断，仍应是大小写敏感。
	if CaseInsensitive(filepath.Join(dir, "missing", "child")) {
		t.Fatal("Linux 下不存在的子路径应按大小写敏感处理")
	}
}

func TestCaseInsensitiveLinuxMountTypes(t *testing.T) {
	for _, fsType := range []uint32{
		0xFF534D42, // CIFS / SMB1
		0xFE534D42, // SMB2 / SMB3
		0x2011BAB0, // exfat
		0x4D44,     // msdos / vfat
		0x5346544E, // ntfs3
		0x65735546, // fuseblk
	} {
		if !caseInsensitiveFSType(fsType) {
			t.Errorf("文件系统类型 %#x 应按大小写不敏感处理", fsType)
		}
	}
	if caseInsensitiveFSType(0xEF53) {
		t.Fatal("ext4 应按大小写敏感处理")
	}
}

func TestCaseInsensitiveLinuxStatfsFailureStopsAtRoot(t *testing.T) {
	orig := statfsForCase
	t.Cleanup(func() { statfsForCase = orig })
	calls := 0
	statfsForCase = func(string, *syscall.Statfs_t) error {
		calls++
		return errors.New("statfs failed")
	}
	if CaseInsensitive(filepath.Join(t.TempDir(), "missing", "child")) {
		t.Fatal("statfs 持续失败时应按大小写敏感处理")
	}
	if calls < 2 {
		t.Fatalf("应沿父目录向上回溯，实际只调用了 %d 次 statfs", calls)
	}
}
