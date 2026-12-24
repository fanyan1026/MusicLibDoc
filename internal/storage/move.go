package storage

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
)

// renameNoReplace 是测试注入点：跨设备回退无法在单测里真正造两个挂载点，
// 用变量模拟 rename 返回 EXDEV。
var renameNoReplace = atomicfs.RenameNoReplace

// removeSource 是测试注入点：模拟「已发布目标但删除源文件失败」。
var removeSource = os.Remove

// ErrSourceKept 表示跨设备移动已把目标复制、校验并发布成功，但删除源文件失败。
// 调用方据此区分「目标已存在（什么都没做）」和「已落位但源残留」，
// 避免把后者误报成前者。
var ErrSourceKept = errors.New("目标已发布但删除源文件失败")

// MoveNoReplace 把文件移到目标路径，目标已存在时返回 fs.ErrExist，绝不覆盖。
//
// 同盘走 atomicfs.RenameNoReplace；rename 返回跨设备错误时退化为
// 「复制到目标目录临时文件 → 校验大小与 SHA-256 → no-replace 发布 → 删源」。
// 这条回退覆盖「软件和库在同一设备、但不在同一个盘」：待整理目录在系统盘、
// 音乐库在内置数据盘时，裸 os.Rename 会 EXDEV。
func MoveNoReplace(src, dst string) error {
	if err := renameNoReplace(src, dst); err == nil {
		return nil
	} else if errors.Is(err, fs.ErrExist) {
		return err
	} else if !isCrossDevice(err) {
		return err
	}
	return copyMoveNoReplace(src, dst)
}

func copyMoveNoReplace(src, dst string) error {
	before, err := os.Stat(src)
	if err != nil {
		return err
	}
	if before.IsDir() {
		return fmt.Errorf("%w：%s", ErrNotDir, src)
	}
	srcFile, err := os.Open(src) // #nosec G304 -- src 由调用方校验在库/待整理目录内
	if err != nil {
		return err
	}
	// stat 与 open 之间源路径可能被替换：确认打开的是 stat 看到的同一个文件。
	opened, statErr := srcFile.Stat()
	if statErr != nil {
		_ = srcFile.Close()
		return statErr
	}
	if !sourceMatches(before, opened) {
		_ = srcFile.Close()
		return fmt.Errorf("%w：打开时源文件已被替换或修改，未移动", errSourceChanged)
	}
	tmpName, sum, err := stageCopy(srcFile, before, dst)
	closeErr := srcFile.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		_ = os.Remove(tmpName)
		return closeErr
	}
	if err := verifyCopy(tmpName, before.Size(), sum); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	// 发布前再按路径确认一次：复制期间源可能被别的进程替换成另一个 inode，
	// 即使打开句柄里的旧文件没变，也不能把旧内容发布后去删新文件。
	if err := confirmSourceAtPath(src, before); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := renameNoReplace(tmpName, dst); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	syncDirQuiet(filepath.Dir(dst))
	// 发布后、删除前再复核路径指向的仍是同一个文件（含大小与 mtime）。
	// 此时目标已就位：若源被替换/改写，保留当前源文件并返回 ErrSourceKept，
	// 绝不能删掉刚被换进来的新文件。
	if err := confirmSourceAtPath(src, before); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("%w（已复制到 %s，但源文件在提交后发生变化：%v）", ErrSourceKept, filepath.Base(dst), err)
	}
	if err := removeSource(src); err != nil {
		return fmt.Errorf("%w（已复制到 %s，删除原文件失败：%v）", ErrSourceKept, filepath.Base(dst), err)
	}
	return nil
}

// errSourceChanged 表示跨设备移动期间源路径不再是开始时看到的那个文件。
var errSourceChanged = errors.New("移动期间源文件发生变化")

// sourceMatches 比较同一个文件的两个快照：inode 身份、大小与修改时间必须一致。
func sourceMatches(before, after os.FileInfo) bool {
	return os.SameFile(before, after) &&
		after.Size() == before.Size() &&
		after.ModTime().Equal(before.ModTime())
}

// confirmSourceAtPath 按路径重新 stat 源文件，确认仍是开始时那个文件且未被改写。
func confirmSourceAtPath(src string, before os.FileInfo) error {
	now, err := os.Stat(src)
	if err != nil {
		return err
	}
	if !sourceMatches(before, now) {
		return fmt.Errorf("%w：源文件路径已被替换或修改，未移动", errSourceChanged)
	}
	return nil
}

// stageCopy 把源写进目标目录的临时文件，返回临时名与源内容哈希。
// 任何失败都由本函数清理临时文件，调用方只在成功后负责发布。
func stageCopy(srcFile *os.File, before os.FileInfo, dst string) (string, []byte, error) {
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".mldmove-*")
	if err != nil {
		return "", nil, err
	}
	tmpName := tmp.Name()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(tmpName)
		}
	}()
	mode := before.Mode().Perm()
	if mode == 0 {
		mode = 0o644
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return "", nil, err
	}
	hasher := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, hasher), srcFile); err != nil {
		_ = tmp.Close()
		return "", nil, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", nil, err
	}
	if err := tmp.Close(); err != nil {
		return "", nil, err
	}
	// 复制期间源被改写时，临时文件已经不是一份完整快照：丢弃，不发布。
	after, err := srcFile.Stat()
	if err != nil {
		return "", nil, err
	}
	if !sourceMatches(before, after) {
		return "", nil, errors.New("复制期间源文件发生变化，未移动")
	}
	keep = true
	return tmpName, hasher.Sum(nil), nil
}

func verifyCopy(path string, wantSize int64, wantSum []byte) error {
	f, err := os.Open(path) // #nosec G304 -- path 是刚创建的临时文件
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return err
	}
	if n != wantSize {
		return fmt.Errorf("复制后大小不一致：写入 %d，读回 %d", wantSize, n)
	}
	if !bytes.Equal(h.Sum(nil), wantSum) {
		return errors.New("复制后内容校验失败，已放弃移动")
	}
	return nil
}

func syncDirQuiet(dir string) {
	d, err := os.Open(dir) // #nosec G304 -- dir 是目标文件父目录
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}

// isCrossDevice 由平台文件提供 errno 判断；测试通过 errCrossDevice 注入。
func isCrossDevice(err error) bool { return errors.Is(err, errCrossDevice) }
