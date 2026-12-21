//go:build unix

package storage

import (
	"errors"
	"strings"
	"syscall"
)

// isReadOnlyFS 判断错误是否来自只读文件系统（EROFS）。
// 与 EACCES/EPERM 分开提示：EROFS 是存储池/挂载只读，重新授权目录没用。
func isReadOnlyFS(err error) bool {
	return errors.Is(err, syscall.EROFS)
}

// isOffline 判断错误是否来自网络存储不可达/断开。
// ENOENT 不在这里：目录真的不存在时提示「存储池未挂载或路径填错」更准确。
func isOffline(err error) bool {
	for _, target := range []error{
		syscall.ENETUNREACH, syscall.EHOSTUNREACH, syscall.EHOSTDOWN,
		syscall.ENOTCONN, syscall.ETIMEDOUT, syscall.ECONNREFUSED,
		syscall.ECONNRESET, syscall.ESTALE,
	} {
		if errors.Is(err, target) {
			return true
		}
	}
	return isOfflineText(err)
}

// isOfflineText 兜底识别没有 errno 的网络错误（部分 FUSE/SMB 客户端只给字符串）。
func isOfflineText(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, s := range []string{
		"host is down", "host is unreachable", "network is unreachable",
		"connection timed out", "connection reset", "not connected",
		"stale file handle", "transport endpoint is not connected",
	} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

var errCrossDevice error = syscall.EXDEV
