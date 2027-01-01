//go:build !windows

package main

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// lockInstanceFile 用 flock 对数据目录锁文件加独占非阻塞锁；进程崩溃或退出
// 时内核自动释放，不需要也无法靠删除锁文件来解锁。
func lockInstanceFile(f *os.File) error {
	for {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		return err
	}
}

func unlockInstanceFile(f *os.File) error {
	return unix.Flock(int(f.Fd()), unix.LOCK_UN)
}
