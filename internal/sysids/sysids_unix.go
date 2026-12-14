//go:build !windows

// Package sysids 提供进程/文件的 Unix 属主信息，仅用于试听诊断展示。
package sysids

import (
	"os"
	"syscall"
)

// FileIDs 返回文件/目录的 Unix uid/gid，供诊断展示应用账号与文件属主的差异。
func FileIDs(fi os.FileInfo) (int, int) {
	if fi == nil {
		return -1, -1
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int(st.Uid), int(st.Gid)
	}
	return -1, -1
}

// ProcessIDs 返回当前进程（飞牛应用账号）的 uid/gid。
func ProcessIDs() (int, int) {
	return os.Getuid(), os.Getgid()
}
