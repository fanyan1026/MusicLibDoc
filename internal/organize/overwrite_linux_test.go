//go:build linux

package organize

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// 正常覆盖交换：备份保持旧内容，目标换成新文件，临时 part 清理掉。
func TestLinuxOverwriteExchangePublishesAtomically(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "part")
	dst := filepath.Join(dir, "dst")
	backup := filepath.Join(dir, "backup")
	if err := os.WriteFile(src, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(dst, backup); err != nil {
		t.Fatalf("建硬链接备份失败：%v", err)
	}
	if err := publishOverwrite(src, dst, backup); err != nil {
		t.Fatalf("覆盖发布失败：%v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "new" {
		t.Fatalf("目标内容应为新文件：%q", got)
	}
	if got, _ := os.ReadFile(backup); string(got) != "old" {
		t.Fatalf("备份应保留旧文件：%q", got)
	}
	if _, err := os.Stat(src); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("交换后的旧链接应已清理：%v", err)
	}
}

// 备份后被并发写入同名目标：不能静默覆盖，交换必须换回并返回冲突。
func TestLinuxOverwriteExchangeRefusesConcurrentTarget(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "part")
	dst := filepath.Join(dir, "dst")
	backup := filepath.Join(dir, "backup")
	if err := os.WriteFile(src, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(dst, backup); err != nil {
		t.Fatalf("建硬链接备份失败：%v", err)
	}
	// 模拟另一进程在备份后替换了目标。
	if err := os.Remove(dst); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("concurrent"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := publishOverwrite(src, dst, backup)
	if !errors.Is(err, fs.ErrExist) {
		t.Fatalf("并发目标应报 fs.ErrExist，实际 %v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "concurrent" {
		t.Fatalf("并发文件必须原样保留：%q", got)
	}
	if got, _ := os.ReadFile(src); string(got) != "new" {
		t.Fatalf("我们的新文件应换回 part：%q", got)
	}
	if got, _ := os.ReadFile(backup); string(got) != "old" {
		t.Fatalf("旧文件备份不应丢失：%q", got)
	}
}
