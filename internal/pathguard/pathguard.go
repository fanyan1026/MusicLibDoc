// Package pathguard 收口路径解析原语，供不得直接调用 filepath.EvalSymlinks 的业务包使用。
// Windows 上统一用句柄最终路径同时展开符号链接、NTFS junction 与挂载点，
// 避免各处只判断 ModeSymlink 时漏掉 junction。
package pathguard

import (
	"errors"
	"io/fs"
	"path/filepath"
)

// ResolveSymlinks 返回路径解析全部符号链接与目录联接后的真实最终路径。
// 目标不存在时返回包装后的 fs.ErrNotExist；解析失败返回错误，调用方必须失败关闭。
func ResolveSymlinks(path string) (string, error) {
	return resolveSymlinks(path)
}

// ResolveSymlinksAllowMissing 解析路径中的符号链接/目录联接，同时保留尚不存在
// 的末尾路径分量。用于“文件可能还没落盘”的场景：先解析最近的已存在祖先目录，
// 再把缺失的分量接回去，避免调用方各自捕获错误后退化成直接调用 EvalSymlinks。
// 非“不存在”错误（权限、非法路径等）仍然失败关闭。
func ResolveSymlinksAllowMissing(path string) (string, error) {
	clean := filepath.Clean(path)
	real, err := ResolveSymlinks(clean)
	if err == nil {
		return real, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	var missing []string
	cur := clean
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", err
		}
		missing = append(missing, filepath.Base(cur))
		cur = parent
		real, err = ResolveSymlinks(cur)
		if err == nil {
			for i := len(missing) - 1; i >= 0; i-- {
				real = filepath.Join(real, missing[i])
			}
			return real, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	}
}
