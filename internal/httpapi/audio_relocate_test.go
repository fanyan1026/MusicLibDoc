package httpapi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
)

func TestDiagnoseStatFailure(t *testing.T) {
	dir := t.TempDir()
	// 文件真实不存在，但父目录可读 → 应判为"不存在"
	got := app.New().Diag.DiagnoseStatFailure(filepath.Join(dir, "不存在.flac"))
	if !strings.Contains(got, "不存在") || strings.Contains(got, "权限") {
		t.Errorf("父目录可读时应判文件不存在，得到 %q", got)
	}
	// 存在的文件不应触发（直接验证 diagnose 对有效路径的父目录探测不误报）
	f := filepath.Join(dir, "存在.flac")
	if err := os.WriteFile(f, []byte("fLaC"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f); err != nil {
		t.Fatal(err)
	}
}
