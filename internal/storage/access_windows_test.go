//go:build windows

package storage

import (
	"os"
	"testing"
)

func TestWindowsErrnoClassification(t *testing.T) {
	if !isOffline(&os.LinkError{Op: "open", Old: `\\nas\music`, Err: errBadNetPath}) {
		t.Fatal("网络路径不存在应识别为离线")
	}
	if !isOffline(&os.LinkError{Op: "read", Old: `\\nas\music\a.flac`, Err: errNetNameDeleted}) {
		t.Fatal("网络名失效应识别为离线")
	}
	if !isReadOnlyFS(&os.LinkError{Op: "write", Old: `D:\music\a.flac`, Err: errWriteProtect}) {
		t.Fatal("写保护卷应识别为只读")
	}
	if !isCrossDevice(&os.LinkError{Op: "rename", Old: `C:\a`, New: `D:\b`, Err: errNotSameDevice}) {
		t.Fatal("跨卷 rename 应识别为跨设备")
	}
}
