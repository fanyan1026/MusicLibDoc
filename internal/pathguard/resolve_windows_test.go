//go:build windows

package pathguard

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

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

func TestResolveSymlinksJunction(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "target")
	link := filepath.Join(base, "junction")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("cmd", "/C", "mklink", "/J", link, target).CombinedOutput()
	if err != nil {
		t.Skipf("本机不能创建目录 junction：%v\n%s", err, out)
	}
	t.Cleanup(func() { _ = os.Remove(link) })
	got, err := ResolveSymlinks(link)
	if err != nil {
		t.Fatalf("ResolveSymlinks(junction): %v", err)
	}
	want, err := ResolveSymlinks(target)
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("junction 应解析到真实目标 %q，实际 %q", want, got)
	}
}

func TestResolveSymlinksMissingIsNotExist(t *testing.T) {
	if _, err := ResolveSymlinks(filepath.Join(t.TempDir(), "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("不存在的路径应返回 fs.ErrNotExist，实际 %v", err)
	}
	if _, err := ResolveSymlinks("bad\x00path"); err == nil {
		t.Fatal("含 NUL 的非法路径应返回错误")
	}
	if _, err := ResolveSymlinks(filepath.Join(t.TempDir(), `bad<>name`)); err == nil {
		t.Fatal("含非法字符的路径应返回错误")
	}
}

func TestResolveSymlinksFinalPathErrors(t *testing.T) {
	origFinal := finalPathByHandle
	t.Cleanup(func() { finalPathByHandle = origFinal })
	existing := t.TempDir()

	t.Run("non_insufficient_error", func(t *testing.T) {
		finalPathByHandle = func(windows.Handle, *uint16, uint32, uint32) (uint32, error) {
			return 0, windows.ERROR_ACCESS_DENIED
		}
		if _, err := ResolveSymlinks(existing); !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			t.Fatalf("应原样返回最终路径查询错误，实际 %v", err)
		}
	})

	t.Run("retry_after_short_success_and_buffer", func(t *testing.T) {
		calls := 0
		finalPathByHandle = func(_ windows.Handle, buf *uint16, buflen uint32, _ uint32) (uint32, error) {
			calls++
			if calls == 1 {
				// 第一次直接成功但声称需要更多字符，触发扩容后重查。
				return buflen + 7, nil
			}
			return 0, nil
		}
		got, err := ResolveSymlinks(existing)
		if err != nil || got != "" || calls != 2 {
			t.Fatalf("扩容重查后应成功返回，got=%q err=%v calls=%d", got, err, calls)
		}
	})

	t.Run("insufficient_buffer_retry_success", func(t *testing.T) {
		calls := 0
		finalPathByHandle = func(_ windows.Handle, _ *uint16, buflen uint32, _ uint32) (uint32, error) {
			calls++
			if calls == 1 {
				return buflen + 1, windows.ERROR_INSUFFICIENT_BUFFER
			}
			return 0, nil
		}
		got, err := ResolveSymlinks(existing)
		if err != nil || got != "" || calls != 2 {
			t.Fatalf("缓冲区不足扩容后应成功返回，got=%q err=%v calls=%d", got, err, calls)
		}
	})

	t.Run("insufficient_buffer_exhausted", func(t *testing.T) {
		calls := 0
		finalPathByHandle = func(_ windows.Handle, _ *uint16, buflen uint32, _ uint32) (uint32, error) {
			calls++
			return buflen + 1, windows.ERROR_INSUFFICIENT_BUFFER
		}
		if _, err := ResolveSymlinks(existing); err == nil {
			t.Fatal("连续 4 次缓冲区不足应返回错误")
		}
		if calls != 4 {
			t.Fatalf("应在第 4 次后停止重试，实际调用 %d 次", calls)
		}
	})
}

func TestCaseInsensitiveOnWindows(t *testing.T) {
	if !CaseInsensitive(t.TempDir()) {
		t.Fatal("Windows 路径应按大小写不敏感处理")
	}
}
