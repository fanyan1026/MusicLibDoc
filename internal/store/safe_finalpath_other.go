//go:build !windows

package store

import "path/filepath"

// 非 Windows 平台没有 junction，filepath.EvalSymlinks 已能展开符号链接。
func safeFinalPath(p string) (string, error) {
	return filepath.EvalSymlinks(p)
}
