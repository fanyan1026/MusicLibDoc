//go:build windows

package media

import "os"

// Windows 上没有便宜可用的 Nlink 读取（需要 GetFileInformationByHandle），
// 本地开发环境不存在多硬链接去重库，直接返回 1 让 staging 继续走硬链接。
func linkCount(path string) uint64 {
	if _, err := os.Lstat(path); err != nil {
		return 2
	}
	return 1
}
