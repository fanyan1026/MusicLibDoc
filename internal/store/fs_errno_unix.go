//go:build unix

package store

import (
	"errors"
	"syscall"
)

// isReadOnlyFS 判断错误是否来自只读文件系统（EROFS）。
// 与 EACCES/EPERM 分开提示：EROFS 是存储池/挂载只读，重新授权目录没用。
func isReadOnlyFS(err error) bool {
	return errors.Is(err, syscall.EROFS)
}
