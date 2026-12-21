//go:build windows

package atomicfs

import (
	"errors"
	"io/fs"
	"os"

	"golang.org/x/sys/windows"
)

// RenameNoReplace 用 MoveFile（不带 REPLACE_EXISTING）发布；目标存在时返回 fs.ErrExist。
// os.Rename 在 Windows 上会替换目标，不能用于“绝不覆盖”的发布。
func RenameNoReplace(src, dst string) error {
	from, err := windows.UTF16PtrFromString(src)
	if err != nil {
		return &os.LinkError{Op: "rename", Old: src, New: dst, Err: err}
	}
	to, err := windows.UTF16PtrFromString(dst)
	if err != nil {
		return &os.LinkError{Op: "rename", Old: src, New: dst, Err: err}
	}
	if err := windows.MoveFile(from, to); err != nil {
		if errors.Is(err, windows.ERROR_ALREADY_EXISTS) || errors.Is(err, windows.ERROR_FILE_EXISTS) {
			return fs.ErrExist
		}
		return &os.LinkError{Op: "rename", Old: src, New: dst, Err: err}
	}
	return nil
}
