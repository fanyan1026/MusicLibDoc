//go:build !windows

package store

import (
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

// 降权（run-as 应用账号）后 os.Chown 会因没有 CAP_CHOWN 而失败，
// 每首曲目都打会刷爆日志，这里只提示一次。
var ownerWarnOnce sync.Once

// PreserveOwner 让原子替换后的临时文件沿用原文件 uid/gid；目标文件不存在时
// 继承父目录 uid/gid。以 root 或飞牛应用账号写用户曲库时，避免把歌词/封面
// 变成错误属主。非 POSIX 文件系统或没有权限时跳过，并给出一次 WARN。
func PreserveOwner(tmp, target string) {
	uid, gid := -1, -1
	if st, err := os.Stat(target); err == nil {
		if sys, ok := st.Sys().(*syscall.Stat_t); ok {
			uid, gid = int(sys.Uid), int(sys.Gid)
		}
	}
	if uid < 0 || gid < 0 {
		if st, err := os.Stat(filepath.Dir(target)); err == nil {
			if sys, ok := st.Sys().(*syscall.Stat_t); ok {
				uid, gid = int(sys.Uid), int(sys.Gid)
			}
		}
	}
	if uid >= 0 && gid >= 0 {
		if err := os.Chown(tmp, uid, gid); err != nil {
			ownerWarnOnce.Do(func() {
				Logf("WARN", "Cannot align the written file's owner with the original (normal when running unprivileged; the file will belong to the app account): "+err.Error())
			})
		}
	}
}

// DataDirACLResetCommand 在非 Windows 平台为空：数据目录权限由文件属主与模式位控制，
// 没有 icacls 这类 DACL 继承重置命令。
func DataDirACLResetCommand() string { return "" }

// secureDirACL 在非 Windows 平台由 MkdirAll 的 0750 模式与 umask 控制权限，无需额外动作。
func secureDirACL(string) error { return nil }

// isMountRoot 判断真实目录是否是根目录或挂载点根：指向 / 的软链在解析后
// 会落在这里被拒绝；普通顶层目录（/music 等）与父目录同设备，仍允许。
func isMountRoot(real string) bool {
	clean := filepath.Clean(real)
	if clean == string(os.PathSeparator) {
		return true
	}
	parent := filepath.Dir(clean)
	if parent == clean {
		return true
	}
	fi, err := os.Stat(clean)
	if err != nil || fi == nil || !fi.IsDir() {
		return false
	}
	pi, err := os.Stat(parent)
	if err != nil || pi == nil || !pi.IsDir() {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	pst, ok := pi.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	return st.Dev != pst.Dev
}
