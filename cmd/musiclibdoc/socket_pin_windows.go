//go:build windows

package main

import "os"

// pinSocketInode 在 Windows 上保持原有 os.SameFile 复核；Unix 侧才需要处理
// unlink 后 inode 立即复用导致同一性误判的问题。
func pinSocketInode(string) (string, os.FileInfo, error) {
	return "", nil, nil
}
