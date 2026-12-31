//go:build !windows

package pathguard

import "path/filepath"

// resolveSymlinks 在非 Windows 平台没有 junction，filepath.EvalSymlinks 已覆盖全部链接。
func resolveSymlinks(path string) (string, error) {
	return filepath.EvalSymlinks(path)
}
