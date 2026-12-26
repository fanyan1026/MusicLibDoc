//go:build windows

package atomicfs

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// renameRetryDelays 是 Windows 瞬态改名失败的退避序列：杀软/索引器/备份软件
// 短暂持有目标文件时，Access denied / sharing violation 往往在几十毫秒内消失。
// 有界重试 5 次、累计等待 155ms，避免把确定性的权限/路径/跨盘错误拖成卡顿。
var renameRetryDelays = []time.Duration{
	5 * time.Millisecond,
	10 * time.Millisecond,
	20 * time.Millisecond,
	40 * time.Millisecond,
	80 * time.Millisecond,
}

// renameOnce 供测试注入瞬态失败，生产路径固定为 os.Rename。
var renameOnce = os.Rename

// RenameRetry 用 os.Rename 覆盖式发布，并在 Windows 上对杀软/索引器/SMB
// 造成的短暂锁冲突做有界重试。其他错误（目标被占用为目录、跨设备、路径非法等）
// 立即返回，调用方沿用原有的失败处理。
func RenameRetry(src, dst string) error {
	err := renameOnce(src, dst)
	for _, delay := range renameRetryDelays {
		if err == nil || !isTransientRenameError(err) {
			return err
		}
		time.Sleep(delay)
		err = renameOnce(src, dst)
	}
	return err
}

func isTransientRenameError(err error) bool {
	return errors.Is(err, windows.ERROR_ACCESS_DENIED) ||
		errors.Is(err, windows.ERROR_SHARING_VIOLATION) ||
		errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}
