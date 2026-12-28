package filetx

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestPublishOverwriteWhenTargetAbsent(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "part")
	dst := filepath.Join(dir, "dst")
	if err := os.WriteFile(src, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := PublishOverwrite(src, dst, ""); err != nil {
		t.Fatalf("目标不存在时覆盖发布应成功：%v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "new" {
		t.Fatalf("发布内容不对：%q", got)
	}
	if _, err := os.Stat(src); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("发布后源文件应移走：%v", err)
	}
}

func TestRestoreOverwriteWhenTargetAbsent(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "backup")
	dst := filepath.Join(dir, "dst")
	if err := os.WriteFile(src, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RestoreOverwrite(src, dst); err != nil {
		t.Fatalf("目标不存在时回滚应成功：%v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "old" {
		t.Fatalf("回滚内容不对：%q", got)
	}
}

func TestRestoreOverwriteConcurrentTarget(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		t.Skip("该平台没有 no-replace 改名原语")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "backup")
	dst := filepath.Join(dir, "dst")
	if err := os.WriteFile(src, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("concurrent"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RestoreOverwrite(src, dst); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("并发目标应返回 ErrExist：%v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "concurrent" {
		t.Fatalf("并发目标不应被覆盖：%q", got)
	}
}
