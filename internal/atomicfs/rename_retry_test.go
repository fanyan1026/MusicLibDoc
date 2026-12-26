package atomicfs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRenameRetryMovesFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	dst := filepath.Join(dir, "dst")
	if err := os.WriteFile(src, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RenameRetry(src, dst); err != nil {
		t.Fatalf("RenameRetry 失败：%v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "new" {
		t.Fatalf("目标内容未覆盖：%q", got)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("改名后源文件应消失：%v", err)
	}
}
