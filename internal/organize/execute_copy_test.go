package organize

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// 源文件可 stat、但读取阶段失败（这里用目录模拟 EISDIR）时，错误必须标记为
// 源读取错误，调用方才能按源目录给出授权提示，而不是误报目标目录不可写。
func TestCopyFileWithModeReadErrorIsSrcReadError(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src-is-dir")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "dst.bin")
	err := copyFileWithMode(src, dst, 0o644)
	if err == nil {
		t.Fatal("从目录复制应当失败")
	}
	var se *srcReadError
	if !errors.As(err, &se) {
		t.Fatalf("读取阶段的错误应标记为 srcReadError，实际：%v", err)
	}
	_ = os.Remove(dst)
}
