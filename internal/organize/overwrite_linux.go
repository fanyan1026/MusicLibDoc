//go:build linux

package organize

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"github.com/fanyan1026/MusicLibDoc/internal/filetx"
	"golang.org/x/sys/unix"
)

// publishOverwrite 在 Linux（fnOS）上用 RENAME_EXCHANGE 原子交换发布：
// 目标在备份后被并发替换时，交换出来的内容不会与旧文件备份同 inode，立即换回并
// 报冲突，绝不静默覆盖并发创建的同名文件。正常路径交换后备份仍保存旧文件，
// 交换出的旧链接清掉即可。
func publishOverwrite(src, dst, backup string) error {
	if _, err := os.Lstat(dst); errors.Is(err, fs.ErrNotExist) {
		// 备份是把旧文件挪走（硬链接不可用）或目标恰好消失：走 no-replace 发布，
		// 保证并发出现的同名文件不会被覆盖。
		return atomicfs.RenameNoReplace(src, dst)
	} else if err != nil {
		return err
	}
	if backup == "" {
		return errors.New("覆盖发布缺少旧文件备份，已拒绝覆盖以免误盖同名文件")
	}
	if err := unix.Renameat2(unix.AT_FDCWD, src, unix.AT_FDCWD, dst, unix.RENAME_EXCHANGE); err != nil {
		if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOTSUP) {
			return fmt.Errorf("文件系统不支持 RENAME_EXCHANGE（%v），已放弃覆盖以免误盖同名文件", err)
		}
		return err
	}
	if sameExistingFile(src, backup) {
		// 交换出来的确实是备份里的旧目标：目标位置已是新文件，旧内容仍由 backup 持有。
		_ = os.Remove(src)
		filetx.SyncDirQuiet(filepath.Dir(dst))
		return nil
	}
	// 目标在备份后被别的进程替换：换回原位，恢复并发文件；返回 ErrExist 交上层按冲突处理。
	if uerr := unix.Renameat2(unix.AT_FDCWD, src, unix.AT_FDCWD, dst, unix.RENAME_EXCHANGE); uerr != nil {
		return fmt.Errorf("%w: %v", errOverwriteExchangeUndoFailed, uerr)
	}
	return fs.ErrExist
}

// restoreOverwrite 回滚旧文件同样不能用覆盖式 rename：目标若在失败窗口被并发创建，
// 必须返回 ErrExist 让上层保留并发文件并报 unknown（备份路径会交给用户）。
func restoreOverwrite(src, dst string) error { return atomicfs.RenameNoReplace(src, dst) }
