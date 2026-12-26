package storage

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"testing"
)

func TestCheckDirAccess(t *testing.T) {
	dir := t.TempDir()
	if err := CheckDirAccess(dir, true); err != nil {
		t.Fatalf("临时目录应可读写：%v", err)
	}
	missing := dir + string(os.PathSeparator) + "missing"
	if err := CheckDirAccess(missing, false); err == nil {
		t.Fatal("不存在的目录应返回错误")
	}
	// 检查不应留下临时文件。
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), probeFilePrefix) {
			t.Fatalf("探测临时文件未清理：%s", e.Name())
		}
	}
}

// 目录能新建、能删除，但改名覆盖被拒（sticky bit/ACL/SMB 只读目标）时
// 必须判不可写，且探测文件要清理干净。
func TestCheckDirAccessRejectsFailedRenameOverwrite(t *testing.T) {
	dir := t.TempDir()
	old := probeRenameFile
	probeRenameFile = func(src, dst string) error {
		return &fs.PathError{Op: "rename", Path: src, Err: fs.ErrPermission}
	}
	t.Cleanup(func() { probeRenameFile = old })
	err := CheckDirAccess(dir, true)
	if err == nil {
		t.Fatal("改名覆盖失败时不能判目录可写")
	}
	if got := Classify(err); got != RootPermission {
		t.Fatalf("改名覆盖权限错误应归为 RootPermission，实际 %v（%v）", got, err)
	}
	ents, rerr := os.ReadDir(dir)
	if rerr != nil {
		t.Fatal(rerr)
	}
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), probeFilePrefix) {
			t.Fatalf("探测失败后仍残留临时文件：%s", e.Name())
		}
	}
}

func TestDescribeFSAccessErrorPermission(t *testing.T) {
	err := fmt.Errorf("open: %w", fs.ErrPermission)
	msg := DescribeFSAccessError(err, "/vol1/music", true)
	if !strings.Contains(msg, "访问权限") || !strings.Contains(msg, "/vol1/music") {
		t.Fatalf("权限错误提示缺少目录或授权指引：%s", msg)
	}
	if !strings.Contains(msg, "写入") {
		t.Fatalf("写检查应提示「写入」：%s", msg)
	}
	msg = DescribeFSAccessError(err, "/vol1/music", false)
	if !strings.Contains(msg, "读取") {
		t.Fatalf("读检查应提示「读取」：%s", msg)
	}
}

func TestDescribeFSAccessErrorNotExist(t *testing.T) {
	msg := DescribeFSAccessError(fs.ErrNotExist, "/vol1/gone", false)
	if !strings.Contains(msg, "不存在") {
		t.Fatalf("不存在的目录应明确提示：%s", msg)
	}
}

func TestWrapDirWriteErrorIdempotent(t *testing.T) {
	orig := &os.PathError{Op: "open", Path: "/music/a.lrc", Err: fs.ErrPermission}
	once := WrapDirWriteError(orig, "/music/a.lrc")
	twice := WrapDirWriteError(once, "/music/a.lrc")
	if once.Error() != twice.Error() {
		t.Fatalf("重复包装不应改变文案：\n一次：%s\n两次：%s", once.Error(), twice.Error())
	}
	if !errors.Is(twice, fs.ErrPermission) {
		t.Fatal("包装后仍必须能用 errors.Is 判断权限错误")
	}
	if n := strings.Count(twice.Error(), "访问权限"); n != 1 {
		t.Fatalf("授权提示应只出现一次，实际 %d 次：%s", n, twice.Error())
	}
}
