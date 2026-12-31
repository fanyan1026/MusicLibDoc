package pathguard

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolveSymlinks(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("当前环境不支持创建符号链接: %v", err)
	}
	got, err := ResolveSymlinks(link)
	if err != nil {
		t.Fatalf("ResolveSymlinks(%q): %v", link, err)
	}
	want, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("ResolveSymlinks(%q)=%q，应为 %q", link, got, want)
	}
}

func TestResolveSymlinksMissingPath(t *testing.T) {
	if got, err := ResolveSymlinks(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatalf("不存在的路径应返回错误，实际得到 %q", got)
	}
}
