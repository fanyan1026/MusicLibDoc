//go:build windows

package scan

import (
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

type walkDirID struct {
	volume uint32
	hi     uint32
	lo     uint32
}

func walkDirIDOf(path string, _ os.FileInfo) (walkDirID, bool) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return walkDirID{}, false
	}
	// 目录必须带 FILE_FLAG_BACKUP_SEMANTICS 才能用 CreateFile 打开；
	// 只请求读取属性，不修改文件，也不阻止其它进程访问。
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return walkDirID{}, false
	}
	defer windows.CloseHandle(h)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return walkDirID{}, false
	}
	return walkDirID{volume: info.VolumeSerialNumber, hi: info.FileIndexHigh, lo: info.FileIndexLow}, true
}

// walkMaybeDirLink 只对带重解析点属性的条目返回 true，避免给每个普通文件多一次 Stat。
// os.FileInfo.Sys() 返回的是标准库 syscall 的 Win32FileAttributeData，不是 x/sys/windows 的镜像类型。
func walkMaybeDirLink(info os.FileInfo) bool {
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return ok && data.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}
