//go:build !windows && !linux

package organize

import "github.com/fanyan1026/MusicLibDoc/internal/atomicfs"

// 其它类 Unix 平台没有 no-replace/交换改名原语，沿用 POSIX rename 覆盖语义。
// fnOS（Linux）走 overwrite_linux.go 的 RENAME_EXCHANGE 安全发布；此处保留的已知
// 平台边界只影响 macOS/BSD 等非 fnOS 目标。
func publishOverwrite(src, dst, _ string) error { return atomicfs.RenameRetry(src, dst) }

func restoreOverwrite(src, dst string) error { return atomicfs.RenameRetry(src, dst) }
