//go:build linux

package pathguard

import (
	"path/filepath"
	"syscall"
)

// CaseInsensitive 通过挂载文件系统类型判断路径所在文件系统是否大小写不敏感。
// Linux 本地 ext4/xfs/btrfs 等保持大小写敏感语义；SMB/CIFS、exFAT/FAT、
// NTFS 及常见块设备 FUSE（ntfs-3g 等）挂载按大小写不敏感处理。
// 路径不存在时向上找到最近的已存在目录再判断，供入库墓碑键与整理批内重名共用。
func CaseInsensitive(path string) bool {
	return caseInsensitive(path, syscall.Statfs)
}

// caseInsensitive 通过参数注入 statfs，测试无需改写包级变量，也不会与并行用例冲突。
func caseInsensitive(path string, statfs func(string, *syscall.Statfs_t) error) bool {
	p := filepath.Clean(path)
	for {
		var st syscall.Statfs_t
		if err := statfs(p, &st); err == nil {
			return caseInsensitiveFSType(uint32(st.Type))
		}
		parent := filepath.Dir(p)
		if parent == p {
			return false
		}
		p = parent
	}
}

func caseInsensitiveFSType(fsType uint32) bool {
	switch fsType {
	case 0xFF534D42, // CIFS / SMB1
		0xFE534D42, // SMB2 / SMB3
		0x2011BAB0, // exfat
		0x4D44,     // msdos / vfat
		0x5346544E, // ntfs3
		0x65735546: // fuseblk
		return true
	}
	return false
}
