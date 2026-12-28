//go:build !windows

package scan

import (
	"os"
	"syscall"
)

type walkDirID struct {
	dev uint64
	ino uint64
}

func walkDirIDOf(_ string, info os.FileInfo) (walkDirID, bool) {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return walkDirID{}, false
	}
	return walkDirID{dev: uint64(st.Dev), ino: uint64(st.Ino)}, true
}

func walkMaybeDirLink(os.FileInfo) bool { return false }
