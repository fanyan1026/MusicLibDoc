//go:build windows

package organize

import "github.com/fanyan1026/MusicLibDoc/internal/atomicfs"

// Windows 上 rename 不能顶替已存在目标；覆盖路径先由 backupOld 把旧文件挪到
// 隐藏备份，目标位置此时为空。发布和回滚都必须用 no-replace 的 MoveFile，
// 否则提交窗口里新出现的同名文件仍会被覆盖。
func publishOverwrite(src, dst, _ string) error { return atomicfs.RenameNoReplace(src, dst) }

func restoreOverwrite(src, dst string) error { return atomicfs.RenameNoReplace(src, dst) }
