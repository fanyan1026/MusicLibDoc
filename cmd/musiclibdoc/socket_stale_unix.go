//go:build !windows

package main

import (
	"errors"
	"syscall"
)

// isStaleSocketDialError 判断拨号错误是否明确表示「没有监听者」。
func isStaleSocketDialError(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED)
}
