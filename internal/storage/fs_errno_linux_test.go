//go:build linux

package storage

import (
	"os"
	"strings"
	"syscall"
	"testing"
)

// EROFS 与 EACCES 必须走不同提示：前者是存储池/挂载只读，后者才是 ACL 没配。
// 不需要真的挂只读盘：构造带 errno 的 *os.PathError 就能覆盖分支。
func TestIsReadOnlyFSErofs(t *testing.T) {
	ro := &os.PathError{Op: "open", Path: "/mnt/ro/x", Err: syscall.EROFS}
	if !isReadOnlyFS(ro) {
		t.Fatal("EROFS 应识别为只读文件系统")
	}
	if got := DescribeFSAccessError(ro, "/mnt/ro", true); !strings.Contains(got, "只读") {
		t.Fatalf("EROFS 提示应说明只读挂载，实际：%s", got)
	} else if !strings.Contains(got, "SMB/NFS") || !strings.Contains(got, "存储池") {
		t.Fatalf("EROFS 提示应同时覆盖远程只读挂载与本地存储池，实际：%s", got)
	}

	perm := &os.PathError{Op: "open", Path: "/mnt/x", Err: syscall.EACCES}
	if isReadOnlyFS(perm) {
		t.Fatal("EACCES 不应被识别为只读文件系统")
	}
	if got := DescribeFSAccessError(perm, "/mnt/x", true); !strings.Contains(got, "访问权限") {
		t.Fatalf("EACCES 提示应指向飞牛访问权限，实际：%s", got)
	}
}

// TestCheckDirAccessRealEROFS 在真实只读挂载上验证 CheckDirAccess 能拿到 EROFS。
// 默认跳过；在 Linux 实机上设置 MLD_EROFS_DIR 指向一个只读目录后运行。
func TestCheckDirAccessRealEROFS(t *testing.T) {
	dir := os.Getenv("MLD_EROFS_DIR")
	if dir == "" {
		t.Skip("未设置 MLD_EROFS_DIR，跳过真实只读挂载测试")
	}
	err := CheckDirAccess(dir, true)
	if err == nil {
		t.Fatalf("%s 可写，不是只读挂载", dir)
	}
	if !isReadOnlyFS(err) {
		t.Fatalf("期望 EROFS，实际错误: %v", err)
	}
	msg := DescribeFSAccessError(err, dir, true)
	if !strings.Contains(msg, "只读") {
		t.Fatalf("EROFS 提示应说明只读挂载，实际: %s", msg)
	}
}
