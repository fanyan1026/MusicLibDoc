package filetx

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// PublishNoReplace 把已经写完的同目录临时文件发布到最终名，绝不覆盖发布瞬间
// 才出现的同名目标；成功后移走 part，目标已存在时返回 fs.ErrExist 且保留 part。
// 优先硬链接（原子“目标不存在才成功”），文件系统不支持硬链接时先把内容完整
// 复制到同目录临时名并 fsync，再用硬链接或 no-replace 改名发布。
func PublishNoReplace(part, dst string) error {
	if err := os.Link(part, dst); err == nil {
		_ = os.Remove(part)
		syncDirQuiet(filepath.Dir(dst))
		return nil
	} else if errors.Is(err, fs.ErrExist) {
		return err
	}
	if err := copyPublishNoReplace(part, dst); err != nil {
		return err
	}
	_ = os.Remove(part)
	return nil
}

func copyPublishNoReplace(part, dst string) error {
	st, err := os.Stat(part)
	if err != nil {
		return err
	}
	in, err := os.Open(part) // #nosec G304 -- part 为同目录事务暂存文件，由内部流程生成
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".mldpublish-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if err := fillPublishTemp(tmp, in, st.Mode()); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Link(tmpName, dst); err == nil {
		_ = os.Remove(tmpName)
		syncDirQuiet(filepath.Dir(dst))
		return nil
	} else if errors.Is(err, fs.ErrExist) {
		_ = os.Remove(tmpName)
		return err
	}
	if err := fileOps.renameNoReplace(tmpName, dst); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	syncDirQuiet(filepath.Dir(dst))
	return nil
}

func fillPublishTemp(tmp *os.File, src *os.File, mode fs.FileMode) error {
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := fileOps.copy(tmp, src); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	return tmp.Close()
}
