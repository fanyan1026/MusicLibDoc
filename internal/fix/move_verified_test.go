package fix

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMoveFileVerifiedRefusesExistingTarget(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "old.lrc")
	dst := filepath.Join(dir, "new.lrc")
	if err := os.WriteFile(src, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := moveFileVerified(src, dst); err == nil || !strings.Contains(err.Error(), "已存在") {
		t.Fatalf("目标已存在应拒绝，实际 %v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "old" {
		t.Fatalf("目标被覆盖：%q", got)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("拒绝后源文件不应消失：%v", err)
	}
}
