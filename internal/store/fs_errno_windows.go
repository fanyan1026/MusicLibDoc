//go:build windows

package store

import (
	"errors"
	"syscall"
)

// ERROR_WRITE_PROTECT(19)：Windows 上对应「介质写保护 / 只读卷」。
const errWriteProtect syscall.Errno = 19

// isReadOnlyFS 判断错误是否来自只读卷。Windows 没有 EROFS，用 ERROR_WRITE_PROTECT 近似。
func isReadOnlyFS(err error) bool {
	return errors.Is(err, errWriteProtect)
}
