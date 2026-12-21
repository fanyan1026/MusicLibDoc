//go:build unix

package storage

import (
	"os"
	"syscall"
	"testing"
)

func TestUnixErrnoClassification(t *testing.T) {
	if !isOffline(&os.PathError{Op: "open", Path: "/mnt/nas/a.flac", Err: syscall.EHOSTDOWN}) {
		t.Fatal("host down 应识别为离线")
	}
	if !isOffline(&os.PathError{Op: "open", Path: "/mnt/nas/a.flac", Err: syscall.ESTALE}) {
		t.Fatal("stale NFS handle 应识别为离线")
	}
	if !isCrossDevice(&os.LinkError{Op: "rename", Old: "/vol1/a", New: "/vol2/b", Err: syscall.EXDEV}) {
		t.Fatal("EXDEV 应识别为跨设备")
	}
}
