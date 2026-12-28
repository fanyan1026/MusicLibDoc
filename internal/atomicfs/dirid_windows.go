//go:build windows

package atomicfs

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// DirID 是目录在所在卷内的稳定身份（卷序列号 + 文件索引）。
type DirID struct {
	volume uint32
	hi     uint32
	lo     uint32
}

// DirIDOf 用目录句柄读取卷序列号与文件索引；失败时由调用方退回 os.SameFile。
func DirIDOf(path string, _ os.FileInfo) (DirID, bool) {
	p, err := windows.UTF16PtrFromString(dirExtendedPath(path))
	if err != nil {
		return DirID{}, false
	}
	// 目录必须带 FILE_FLAG_BACKUP_SEMANTICS 才能用 CreateFile 打开；
	// 只请求读取属性，不修改文件，也不阻止其它进程访问。
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return DirID{}, false
	}
	defer windows.CloseHandle(h)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return DirID{}, false
	}
	return DirID{volume: info.VolumeSerialNumber, hi: info.FileIndexHigh, lo: info.FileIndexLow}, true
}

// MaybeDirLink 只对带重解析点属性的条目返回 true，避免给每个普通文件多一次 Stat。
// os.FileInfo.Sys() 返回的是标准库 syscall 的 Win32FileAttributeData，不是 x/sys/windows 的镜像类型。
func MaybeDirLink(info os.FileInfo) bool {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return ok && data.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

// dirExtendedPath 给超过 MAX_PATH 的绝对路径补 \\?\ 前缀；未开启系统长路径
// 支持时，裸路径直接调 CreateFile 会失败并退回 os.SameFile。
func dirExtendedPath(path string) string {
	if len(path) < 248 || !filepath.IsAbs(path) ||
		strings.HasPrefix(path, `\\?\`) || strings.HasPrefix(path, `\\.\`) {
		return path
	}
	if strings.HasPrefix(path, `\\`) {
		return `\\?\UNC\` + strings.TrimPrefix(path, `\\`)
	}
	return `\\?\` + path
}
