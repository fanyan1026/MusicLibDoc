//go:build !windows

package media

import (
	"os"
	"syscall"
)

// linkCount 返回文件的硬链接数；查询失败时返回 2，走整份复制这条更保守的路。
func linkCount(path string) uint64 {
	st, err := os.Lstat(path) // #nosec G304 -- path 为已解析的真实音频路径
	if err != nil || st.Sys() == nil {
		return 2
	}
	if l, ok := st.Sys().(*syscall.Stat_t); ok {
		return uint64(l.Nlink)
	}
	return 2
}
