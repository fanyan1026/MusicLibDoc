//go:build windows

package main

import (
	"os"

	"golang.org/x/sys/windows"
)

// lockInstanceFile 用 LockFileEx 对锁文件首字节加独占非阻塞锁；关闭句柄或
// 进程退出时由内核释放。普通 os.OpenFile 共享句柄能打开，但第二个实例的
// LockFileEx 会因字节锁冲突立即返回失败。
func lockInstanceFile(f *os.File) error {
	var ol windows.Overlapped
	return windows.LockFileEx(windows.Handle(f.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ol)
}

func unlockInstanceFile(f *os.File) error {
	var ol windows.Overlapped
	return windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &ol)
}
