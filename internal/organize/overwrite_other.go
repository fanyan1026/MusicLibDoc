//go:build !windows

package organize

import "os"

// 非 Windows 的覆盖路径：Unix 的 rename 可原子顶替，且 backupOld 已用硬链接
// 保留旧内容；沿用原有语义。
func publishOverwrite(src, dst string) error { return os.Rename(src, dst) }

func restoreOverwrite(src, dst string) error { return os.Rename(src, dst) }
