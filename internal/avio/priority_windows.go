//go:build windows

package avio

import (
	"os/exec"
	"syscall"
)

// CREATE_BELOW_NORMAL_PRIORITY_CLASS 让 ffmpeg/ffprobe 以低于正常的优先级启动。
// 试听转码、探针和扫描会同时跑；子进程不降权时 Windows 调度器会把它和浏览器、
// 鼠标输入放在同一档，用户就会看到拖动进度条/移动鼠标时的顿挫。
// 这里只降低子进程，不碰服务进程本身；Short-lived 的 ffprobe 也一并降权，
// 代价可以忽略。
const createBelowNormalPriorityClass = 0x00004000

func lowerChildPriority(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= createBelowNormalPriorityClass
}
