package pathguard

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// createDirLink 在测试中创建目录符号链接；Windows 无创建符号链接权限时退回
// 无需管理员权限的 NTFS junction。两者对 pathguard 都应解析为真实目录。
func createDirLink(t *testing.T, link, target string) bool {
	t.Helper()
	if err := os.Symlink(target, link); err == nil {
		return true
	}
	if runtime.GOOS == "windows" {
		if err := exec.Command("cmd", "/c", "mklink", "/J", link, target).Run(); err == nil {
			t.Cleanup(func() { _ = os.Remove(link) })
			return true
		}
	}
	return false
}

func TestResolveSymlinks(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if !createDirLink(t, link, target) {
		t.Skip("当前环境不支持创建符号链接或目录联接")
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
