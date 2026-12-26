//go:build linux

package organize

import "syscall"

// caseInsensitiveFS 通过挂载文件系统类型判断目标库是否大小写不敏感。
// Linux 本地 ext4/xfs/btrfs 等保持大小写敏感语义；SMB/CIFS、exFAT/FAT、
// NTFS 及常见块设备 FUSE（ntfs-3g 等）挂载按大小写不敏感处理。
func caseInsensitiveFS(path string) bool {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return false
	}
	switch uint32(st.Type) {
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
