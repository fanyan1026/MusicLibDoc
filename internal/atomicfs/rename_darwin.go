//go:build darwin

package atomicfs

import (
	"errors"
	"fmt"
	"io/fs"

	"golang.org/x/sys/unix"
)

// RenameNoReplace 用 renameatx_np(RENAME_EXCL) 发布；目标存在时返回 fs.ErrExist。
// 文件系统/内核不支持时明确失败，不回退覆盖式 rename。
func RenameNoReplace(src, dst string) error {
	err := unix.RenameatxNp(unix.AT_FDCWD, src, unix.AT_FDCWD, dst, unix.RENAME_EXCL)
	if err == nil {
		return nil
	}
	if errors.Is(err, fs.ErrExist) {
		return fs.ErrExist
	}
	if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.ENOTSUP) {
		return fmt.Errorf("文件系统不支持 RENAME_EXCL（%v），已放弃改名以免覆盖同名文件", err)
	}
	return err
}
