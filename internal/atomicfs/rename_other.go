//go:build !linux && !windows

package atomicfs

import "fmt"

// 其它平台没有可移植的 no-replace 改名原语；明确失败比静默覆盖安全。
func RenameNoReplace(src, dst string) error {
	return fmt.Errorf("当前平台没有 no-replace 改名原语，已放弃改名以免覆盖同名文件")
}
