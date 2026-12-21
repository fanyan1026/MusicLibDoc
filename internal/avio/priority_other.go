//go:build !windows

package avio

import "os/exec"

// lowerChildPriority 在非 Windows 平台不做任何事：Linux 的进程/子进程优先级
// 由扫描任务的 nice 机制统一处理，macOS 也不是 NAS 部署目标。
func lowerChildPriority(cmd *exec.Cmd) {}
