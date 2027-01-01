//go:build !linux && !windows && !darwin

package atomicfs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// RenameNoReplace 在缺少原生 no-replace 改名原语的平台（如 BSD）上，用
// “硬链接到目标名（目标存在即失败）+ 删除源名”实现不覆盖发布。它不是单条
// 系统调用，但同样保证目标已存在时返回 fs.ErrExist；不支持硬链接（目录、
// 跨卷、文件系统限制）时明确失败，绝不回退覆盖式 rename。
func RenameNoReplace(src, dst string) error {
	if err := os.Link(src, dst); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fs.ErrExist
		}
		return fmt.Errorf("当前平台无法安全创建不覆盖目标的新名字（%v），已放弃改名以免覆盖同名文件", err)
	}
	if err := os.Remove(src); err != nil {
		if rerr := os.Remove(dst); rerr != nil {
			return fmt.Errorf("改名后清理源文件失败（%v），且无法撤回已创建的目标名（%v）", err, rerr)
		}
		return err
	}
	return nil
}
