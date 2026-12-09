//go:build windows

package store

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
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

// samePath 在 Windows 上按大小写不敏感比较；GetFinalPathName 可能规范化盘符大小写。
func samePath(a, b string) bool {
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}
