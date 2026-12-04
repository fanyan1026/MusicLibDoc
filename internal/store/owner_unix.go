//go:build !windows

package store

import (
	"os"
	"path/filepath"
	"syscall"
)

// PreserveOwner 让原子替换后的临时文件沿用原文件 uid/gid；目标文件不存在时
// 继承父目录 uid/gid。以 root 或飞牛应用账号写用户曲库时，避免把歌词/封面
// 变成错误属主。非 POSIX 文件系统或没有权限时静默跳过。
func PreserveOwner(tmp, target string) {
	uid, gid := -1, -1
	if st, err := os.Stat(target); err == nil {
		if sys, ok := st.Sys().(*syscall.Stat_t); ok {
			uid, gid = int(sys.Uid), int(sys.Gid)
		}
	}
	if uid < 0 || gid < 0 {
		if st, err := os.Stat(filepath.Dir(target)); err == nil {
			if sys, ok := st.Sys().(*syscall.Stat_t); ok {
				uid, gid = int(sys.Uid), int(sys.Gid)
			}
		}
	}
	if uid >= 0 && gid >= 0 {
		_ = os.Chown(tmp, uid, gid)
	}
}
