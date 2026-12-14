//go:build windows

package store

// Windows 上 filepath.EvalSymlinks 只展开符号链接，不展开 NTFS junction
// （目录联接）；junction 会被当成普通目录返回字面路径，SafeInside 就会把
// 指向库外的联接误判为库内。这里用 CreateFile + GetFinalPathNameByHandle
// 取句柄的最终路径，一次同时展开符号链接、junction 和挂载点。

import (
	"errors"
	"io/fs"
	"strings"

	"golang.org/x/sys/windows"
)

func safeFinalPath(p string) (string, error) {
	pathp, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return "", err
	}
	h, err := windows.CreateFile(pathp, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
			return "", fs.ErrNotExist
		}
		return "", err
	}
	defer windows.CloseHandle(h)

	buf := make([]uint16, 512)
	for i := 0; i < 4; i++ {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0) // #nosec G115 -- buf 由 512 或 n+1 分配，远小于 uint32 上限
		if err == nil {
			if int(n) >= len(buf) {
				buf = make([]uint16, n+1)
				continue
			}
			return trimExtendedPrefix(windows.UTF16ToString(buf[:n])), nil
		}
		if !errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) {
			return "", err
		}
		buf = make([]uint16, n+1)
	}
	return "", errors.New("获取最终路径失败：缓冲区多次不足")
}

// GetFinalPathNameByHandle 返回 \\?\C:\... 或 \\?\UNC\server\share\...，
// 去掉扩展前缀后再做 filepath.Rel，避免与普通配置路径前缀不一致。
func trimExtendedPrefix(p string) string {
	if strings.HasPrefix(p, `\\?\UNC\`) {
		return `\\` + p[len(`\\?\UNC\`):]
	}
	if strings.HasPrefix(p, `\\?\`) {
		return p[len(`\\?\`):]
	}
	return p
}
