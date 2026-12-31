//go:build windows

package pathguard

// Windows 上 filepath.EvalSymlinks 只展开符号链接，不展开 NTFS junction
// （目录联接）和挂载点；只判 ModeSymlink 会把指向库外的 junction 误判为库内。
// 这里用 CreateFile + GetFinalPathNameByHandle 取句柄最终路径，一次展开全部
// 重解析点，供 store/path、目录探测、ACL 与路径锁共用。

import (
	"errors"
	"io/fs"
	"strings"

	"golang.org/x/sys/windows"
)

// 测试接缝：真实实现始终是 Windows API，单测可替换以覆盖错误分支。
var (
	createFileForFinalPath = windows.CreateFile
	finalPathByHandle      = windows.GetFinalPathNameByHandle
)

func resolveSymlinks(p string) (string, error) {
	pathp, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return "", err
	}
	h, err := createFileForFinalPath(pathp, 0,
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
		n, err := finalPathByHandle(h, &buf[0], uint32(len(buf)), 0) // #nosec G115 -- buf 由 512 或 n+1 分配，远小于 uint32 上限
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

// trimExtendedPrefix 去掉 \\?\ 或 \\?\UNC\ 扩展前缀，避免与普通配置路径
// 前缀不一致导致 filepath.Rel 误判。
func trimExtendedPrefix(p string) string {
	if strings.HasPrefix(p, `\\?\UNC\`) {
		return `\\` + p[len(`\\?\UNC\`):]
	}
	if strings.HasPrefix(p, `\\?\`) {
		return p[len(`\\?\`):]
	}
	return p
}
