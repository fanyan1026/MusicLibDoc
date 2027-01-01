//go:build !windows && !linux && !darwin

package filetx

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
)

// 其它类 Unix 平台（如 BSD）没有可用的原子交换改名原语。覆盖事务在准备阶段
// 会把旧目标改名为备份（不保留硬链接，见 overwriteSupportsExchange），使目标名
// 短暂为空；发布时只用 no-replace 改名。若目标在窗口内被并发创建则明确失败并
// 保留备份交上层处理，绝不回退覆盖式 rename。
func PublishOverwrite(src, dst, backup string) error {
	if _, err := os.Lstat(dst); errors.Is(err, fs.ErrNotExist) {
		return atomicfs.RenameNoReplace(src, dst)
	} else if err != nil {
		return err
	}
	if backup == "" {
		return errors.New("覆盖发布缺少旧文件备份，已拒绝覆盖以免误盖同名文件")
	}
	return fmt.Errorf("当前平台不支持原子交换覆盖发布，目标已存在，已放弃覆盖以免误盖同名文件")
}

// RestoreOverwrite 回滚旧文件只能用 no-replace：目标若在失败窗口被并发创建，
// 必须返回 ErrExist 让上层保留并发文件并报 unknown（备份路径会交给用户）。
func RestoreOverwrite(src, dst string) error { return atomicfs.RenameNoReplace(src, dst) }

func overwriteSupportsExchange() bool { return false }
