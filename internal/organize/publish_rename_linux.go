//go:build linux

package organize

// 不覆盖式改名的 Linux 实现：renameat2(RENAME_NOREPLACE)。单独成文件是因为
// 只有这一支要用 x/sys/unix，放到通用代码里会让 Windows 构建也拖上 unix 包。

import (
	"errors"
	"fmt"
	"io/fs"

	"golang.org/x/sys/unix"
)

// renameNoReplace 原子改名：dst 已存在时返回 fs.ErrExist，绝不覆盖。
func renameNoReplace(src, dst string) error {
	err := unix.Renameat2(unix.AT_FDCWD, src, unix.AT_FDCWD, dst, unix.RENAME_NOREPLACE)
	if err == nil {
		return nil
	}
	if errors.Is(err, fs.ErrExist) {
		// 统一成 os 的 ErrExist 语义，调用方只认这一个。
		return fs.ErrExist
	}
	if errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.ENOTSUP) {
		// 内核或文件系统（老内核、部分 FUSE/SMB）不认 RENAME_NOREPLACE。
		// 退回覆盖式改名等于可能吃掉用户的同名歌词/封面，只能报错关闭。
		return fmt.Errorf("文件系统不支持 RENAME_NOREPLACE（%v），已放弃发布以免覆盖同名文件", err)
	}
	return err
}
