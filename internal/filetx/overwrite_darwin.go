//go:build darwin

package filetx

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"golang.org/x/sys/unix"
)

// PublishOverwrite 在 macOS 上用 renameatx_np(RENAME_SWAP) 原子交换发布，
// 与 Linux 的 RENAME_EXCHANGE 语义一致：目标在备份后被并发替换时能立即换回并
// 报冲突，绝不静默覆盖并发创建的同名文件。不支持 SWAP 的文件系统明确失败。
func PublishOverwrite(src, dst, backup string) error {
	if _, err := os.Lstat(dst); errors.Is(err, fs.ErrNotExist) {
		return atomicfs.RenameNoReplace(src, dst)
	} else if err != nil {
		return err
	}
	if backup == "" {
		return errors.New("覆盖发布缺少旧文件备份，已拒绝覆盖以免误盖同名文件")
	}
	if err := unix.RenameatxNp(unix.AT_FDCWD, src, unix.AT_FDCWD, dst, unix.RENAME_SWAP); err != nil {
		if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOTSUP) {
			return fmt.Errorf("文件系统不支持 RENAME_SWAP（%v），已放弃覆盖以免误盖同名文件", err)
		}
		return err
	}
	if sameExistingFile(src, backup) {
		// 交换出来的确实是备份里的旧目标：目标位置已是新文件，旧内容仍由 backup 持有。
		_ = os.Remove(src)
		syncDirQuiet(filepath.Dir(dst))
		return nil
	}
	// 目标在备份后被别的进程替换：换回原位，恢复并发文件；返回 ErrExist 交上层按冲突处理。
	if uerr := unix.RenameatxNp(unix.AT_FDCWD, src, unix.AT_FDCWD, dst, unix.RENAME_SWAP); uerr != nil {
		return fmt.Errorf("%w: %v", ErrExchangeUndoFailed, uerr)
	}
	return fs.ErrExist
}

// RestoreOverwrite 回滚旧文件同样不能用覆盖式 rename：目标若在失败窗口被并发创建，
// 必须返回 ErrExist 让上层保留并发文件并报 unknown（备份路径会交给用户）。
func RestoreOverwrite(src, dst string) error { return atomicfs.RenameNoReplace(src, dst) }

func overwriteSupportsExchange() bool { return true }
