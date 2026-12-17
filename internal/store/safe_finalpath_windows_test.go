//go:build windows

package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestSafeFinalPath(t *testing.T) {
	dir := t.TempDir()
	got, err := safeFinalPath(dir)
	if err != nil {
		t.Fatalf("safeFinalPath(%q): %v", dir, err)
	}
	if !samePath(got, dir) {
		t.Fatalf("safeFinalPath = %q，应为 %q", got, dir)
	}
	if _, err := safeFinalPath(filepath.Join(dir, "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("不存在的路径应返回 ErrNotExist，实际 %v", err)
	}
}

func TestTrimExtendedPrefix(t *testing.T) {
	cases := map[string]string{
		`\\?\C:\Music\a.mp3`:            `C:\Music\a.mp3`,
		`\\?\UNC\nas\share\Music\a.mp3`: `\\nas\share\Music\a.mp3`,
		`C:\Music\a.mp3`:                `C:\Music\a.mp3`,
		`\\nas\share\Music\a.mp3`:       `\\nas\share\Music\a.mp3`,
	}
	for in, want := range cases {
		if got := trimExtendedPrefix(in); got != want {
			t.Errorf("trimExtendedPrefix(%q) = %q，应为 %q", in, got, want)
		}
	}
}

// samePath 用文件身份比较，不直接比字符串：Windows 的 GetFinalPathName 会
// 把 8.3 短名（RUNNER~1）展开成长名（runneradmin），两者其实是同一目录。
func samePath(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false
	}
	return os.SameFile(ai, bi)
}
