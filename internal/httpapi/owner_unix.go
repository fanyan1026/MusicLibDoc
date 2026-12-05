//go:build !windows

package httpapi

import (
	"os"
	"syscall"
)

// fileIDs 返回文件/目录的 Unix uid/gid，供试听诊断展示应用账号与文件属主的差异。
func fileIDs(fi os.FileInfo) (int, int) {
	if fi == nil {
		return -1, -1
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int(st.Uid), int(st.Gid)
	}
	return -1, -1
}

// processIDs 返回当前进程（飞牛应用账号）的 uid/gid。
func processIDs() (int, int) {
	return os.Getuid(), os.Getgid()
}
