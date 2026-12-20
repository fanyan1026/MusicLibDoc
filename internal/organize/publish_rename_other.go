//go:build !linux && !windows

package organize

import "fmt"

// 其它平台（darwin 等）没有可移植的 no-replace 改名原语：明确失败，不退回
// 覆盖式 os.Rename。这些平台的常规文件系统都支持硬链接，走不到这里；真走到了
// 说明挂载很特殊，让用户看到明确报错好过悄悄吃掉同名文件。

func renameNoReplace(src, dst string) error {
	return fmt.Errorf("当前平台没有 no-replace 改名原语，已放弃发布以免覆盖同名文件")
}
