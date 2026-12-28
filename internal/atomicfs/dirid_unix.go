//go:build !windows

package atomicfs

import (
	"os"
	"syscall"
)

// DirID 是目录在所在文件系统内的稳定身份（dev + ino）。
type DirID struct {
	dev uint64
	ino uint64
}

// DirIDOf 返回目录文件标识；Unix 直接从 Stat_t 读取。
func DirIDOf(_ string, info os.FileInfo) (DirID, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return DirID{}, false
	}
	return DirID{dev: uint64(st.Dev), ino: uint64(st.Ino)}, true
}

// MaybeDirLink 只在需要额外 Stat 才能判断目录软链的平台上返回 true。
func MaybeDirLink(os.FileInfo) bool { return false }
