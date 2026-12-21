//go:build windows

package storage

import (
	"errors"
	"strings"
	"syscall"
)

// ERROR_WRITE_PROTECT(19)：Windows 上对应「介质写保护 / 只读卷」。
const errWriteProtect syscall.Errno = 19

// isReadOnlyFS 判断错误是否来自只读卷。Windows 没有 EROFS，用 ERROR_WRITE_PROTECT 近似。
func isReadOnlyFS(err error) bool {
	return errors.Is(err, errWriteProtect)
}

// Windows 网络错误码。syscall 包没有全部导出，按 Win32 文档写数值。
const (
	errBadNetPath      syscall.Errno = 53
	errNetNameDeleted  syscall.Errno = 64
	errNetworkUnreach  syscall.Errno = 1231
	errHostUnreach     syscall.Errno = 1232
	errNotConnected    syscall.Errno = 2250
	errConnectionAbort syscall.Errno = 10053
	errSemTimeout      syscall.Errno = 121
	errNotSameDevice   syscall.Errno = 17
)

func isOffline(err error) bool {
	for _, target := range []error{
		errBadNetPath, errNetNameDeleted, errNetworkUnreach, errHostUnreach,
		errNotConnected, errConnectionAbort, errSemTimeout,
	} {
		if errors.Is(err, target) {
			return true
		}
	}
	return isOfflineText(err)
}

func isOfflineText(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, s := range []string{
		"network path was not found", "network name is no longer available",
		"network is unreachable", "host is unreachable", "not connected",
		"connection aborted", "connection reset", "semaphore timeout", "host is down",
		"stale file handle",
	} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

var errCrossDevice error = errNotSameDevice
