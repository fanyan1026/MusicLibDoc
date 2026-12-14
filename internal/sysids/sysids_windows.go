//go:build windows

// Package sysids 提供进程/文件的 Unix 属主信息，仅用于试听诊断展示。
// Windows 上没有 Unix uid/gid 概念，统一返回 -1。
package sysids

import "os"

// FileIDs 在 Windows 上返回 -1, -1。
func FileIDs(fi os.FileInfo) (int, int) { return -1, -1 }

// ProcessIDs 在 Windows 上返回 -1, -1。
func ProcessIDs() (int, int) { return -1, -1 }
