//go:build windows

package httpapi

import "os"

// fileIDs 在 Windows 上没有 Unix 属主概念，诊断里显示为 -1。
func fileIDs(fi os.FileInfo) (int, int) { return -1, -1 }

// processIDs 在 Windows 上没有 Unix uid/gid，诊断里显示为 -1。
func processIDs() (int, int) { return -1, -1 }
