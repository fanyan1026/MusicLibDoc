package pathguard

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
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

func TestResolveSymlinksAllowMissing(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.MkdirAll(filepath.Join(target, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if !createDirLink(t, link, target) {
		t.Skip("当前环境不支持创建符号链接或目录联接")
	}
	// 尾部多级目录都不存在时，应保留缺失分量并拼回真实祖先目录。
	got, err := ResolveSymlinksAllowMissing(filepath.Join(link, "new", "a.flac"))
	if err != nil {
		t.Fatalf("允许缺失的解析失败：%v", err)
	}
	realTarget, err := ResolveSymlinks(target)
	if err != nil {
		t.Fatalf("解析真实目录失败：%v", err)
	}
	if !samePath(got, filepath.Join(realTarget, "new", "a.flac")) {
		t.Fatalf("ResolveSymlinksAllowMissing=%q，应为 %q", got, filepath.Join(realTarget, "new", "a.flac"))
	}
	// 目标本身不存在也应解析其仍存在的祖先（例如库目录被链接到别处）。
	missingTop := filepath.Join(dir, "missing-root", "child", "b.flac")
	if got, err := ResolveSymlinksAllowMissing(missingTop); err != nil {
		t.Fatalf("完全缺失的路径应保留原样：%v", err)
	} else if !samePath(got, missingTop) {
		t.Fatalf("完全缺失路径=%q，应为 %q", got, missingTop)
	}
	// 已存在的路径应与 ResolveSymlinks 完全一致。
	got, err = ResolveSymlinksAllowMissing(link)
	if err != nil {
		t.Fatal(err)
	}
	if realTarget, _ := ResolveSymlinks(target); !samePath(got, realTarget) {
		t.Fatalf("已存在路径应解析到 %q，实际 %q", realTarget, got)
	}
	if _, err := ResolveSymlinksAllowMissing("bad\x00path"); err == nil {
		t.Fatal("非法路径应返回错误")
	}
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return filepath.Clean(a) == filepath.Clean(b) || strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}
