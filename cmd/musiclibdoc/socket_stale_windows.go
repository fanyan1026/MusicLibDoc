//go:build windows

package main

import (
	"errors"

	"golang.org/x/sys/windows"
)

// isStaleSocketDialError 判断拨号错误是否明确表示「没有监听者」。
// Windows 的 AF_UNIX 拒绝连接返回 WSAECONNREFUSED（10061），与标准库
// syscall.ECONNREFUSED 的占位值不同，必须按 Winsock 错误码判断。
func isStaleSocketDialError(err error) bool {
	return errors.Is(err, windows.WSAECONNREFUSED)
}
