package atomicfs

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestRenameNoReplaceRefusesExistingTarget(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		t.Skip("当前平台没有 no-replace 原语")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	dst := filepath.Join(dir, "dst")
	if err := os.WriteFile(src, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RenameNoReplace(src, dst); !errors.Is(err, os.ErrExist) {
		t.Fatalf("目标已存在应返回 os.ErrExist，实际 %v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "old" {
		t.Fatalf("目标被覆盖了：%q", got)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("拒绝后源文件不应消失：%v", err)
	}
	if err := RenameNoReplace(src, filepath.Join(dir, "fresh")); err != nil {
		t.Fatalf("目标不存在时应改名成功：%v", err)
	}
}
