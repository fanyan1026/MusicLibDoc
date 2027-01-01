//go:build !windows

package main

import (
	"os"
	"path/filepath"
)

// pinSocketInode 给待清理的 Unix Socket 建一个临时硬链接作为锚点，让旧 inode
// 在探活期间即使原路径被 unlink 也不会被文件系统立即复用；返回锚点路径、
// 锚点 FileInfo 和清理所需信息。路径已消失时返回 fs.ErrNotExist。
func pinSocketInode(path string) (string, os.FileInfo, error) {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".mld-sock-pin-*")
	if err != nil {
		return "", nil, err
	}
	anchor := f.Name()
	if err := f.Close(); err != nil {
		_ = os.Remove(anchor)
		return "", nil, err
	}
	if err := os.Remove(anchor); err != nil {
		return "", nil, err
	}
	if err := os.Link(path, anchor); err != nil {
		return "", nil, err
	}
	info, err := os.Lstat(anchor)
	if err != nil {
		_ = os.Remove(anchor)
		return "", nil, err
	}
	return anchor, info, nil
}
