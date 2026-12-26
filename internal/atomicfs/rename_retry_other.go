//go:build !windows

package atomicfs

import "os"

// RenameRetry 在非 Windows 平台直接调用 os.Rename；这些平台的覆盖式改名由
// 内核原子完成，不会出现 Windows 杀软/索引器/SMB 导致的瞬态锁冲突。
func RenameRetry(src, dst string) error { return os.Rename(src, dst) }
