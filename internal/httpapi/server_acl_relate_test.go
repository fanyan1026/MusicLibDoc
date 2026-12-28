package httpapi

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func testSameFile(a, b string) bool {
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

func TestUnderSharedRootBounds(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "album", "disc1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "album", "disc1", "song.mp3"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "song.mp3"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	roots := []string{root}
	cases := []struct {
		name string
		path string
		want bool
	}{
		{"共享根自身", root, true},
		{"共享根内文件", filepath.Join(root, "album", "disc1", "song.mp3"), true},
		{"共享根内尚不存在叶子", filepath.Join(root, "album", "new.lrc"), true},
		{"共享根外文件", filepath.Join(outside, "song.mp3"), false},
		{"兄弟前缀目录", filepath.Join(root+"-evil", "song.mp3"), false},
		{"路径穿越到库外", filepath.Join(root, "album", "..", "..", filepath.Base(outside), "song.mp3"), false},
		{"路径穿越后仍在库内", filepath.Join(root, "album", "..", "album", "disc1", "song.mp3"), true},
		{"空路径", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := underSharedRoot(tc.path, roots); got != tc.want {
				t.Fatalf("underSharedRoot(%q) = %v, want %v", tc.path, got, tc.want)
			}
		})
	}

	t.Run("软链边界", func(t *testing.T) {
		insideLink := filepath.Join(root, "alias")
		if err := os.Symlink(filepath.Join(root, "album"), insideLink); err != nil {
			t.Skipf("当前系统不允许创建软链: %v", err)
		}
		escapeLink := filepath.Join(root, "escape")
		if err := os.Symlink(outside, escapeLink); err != nil {
			t.Skipf("当前系统不允许创建软链: %v", err)
		}
		if !underSharedRoot(filepath.Join(insideLink, "disc1", "song.mp3"), roots) {
			t.Fatal("指向共享根内的软链应放行")
		}
		if underSharedRoot(filepath.Join(escapeLink, "song.mp3"), roots) {
			t.Fatal("指向共享根外的软链必须拒绝")
		}
	})

	t.Run("共享根列表归一化后参与判断", func(t *testing.T) {
		oldShared, oldEnv := getSharedFolders, authorizedPathEnv
		t.Cleanup(func() {
			getSharedFolders, authorizedPathEnv = oldShared, oldEnv
			resetACLGate(t)
		})
		getSharedFolders = func(context.Context) ([]string, error) {
			return []string{root + string(os.PathSeparator), "relative/path", "  "}, nil
		}
		authorizedPathEnv = func() []string { return nil }
		resetACLGate(t)

		roots, ok := sharedRootList(context.Background())
		want := filepath.ToSlash(filepath.Clean(root))
		if !ok || len(roots) != 1 || roots[0] != want {
			t.Fatalf("sharedRootList 应经过 normalizeSharedRoot：got=%v want=[%s] ok=%v", roots, want, ok)
		}
		if !underSharedRoot(filepath.Join(root, "album", "disc1", "song.mp3"), roots) {
			t.Fatal("共享根列表归一化后的库内路径应放行")
		}
		if underSharedRoot(filepath.Join(outside, "song.mp3"), roots) {
			t.Fatal("共享根列表归一化后仍需拒绝库外路径")
		}
	})

	t.Run("共享根列表覆盖根路径写法", func(t *testing.T) {
		oldShared, oldEnv := getSharedFolders, authorizedPathEnv
		t.Cleanup(func() {
			getSharedFolders, authorizedPathEnv = oldShared, oldEnv
			resetACLGate(t)
		})
		raw := []string{root + string(os.PathSeparator)}
		if runtime.GOOS == "windows" {
			raw = []string{`C:\`, `C:\Music\`, `\\server\share\Music\`}
		} else {
			raw = []string{"/"}
		}
		getSharedFolders = func(context.Context) ([]string, error) { return raw, nil }
		authorizedPathEnv = func() []string { return nil }
		resetACLGate(t)

		roots, ok := sharedRootList(context.Background())
		if !ok {
			t.Fatal("正常请求的 sharedRootList 结果应可信")
		}
		if runtime.GOOS == "windows" {
			want := []string{"C:/", "C:/Music", "//server/share/Music"}
			if len(roots) != len(want) {
				t.Fatalf("Windows 根路径归一化数量错误：got=%v want=%v", roots, want)
			}
			for i := range want {
				if roots[i] != want[i] {
					t.Fatalf("Windows 根路径归一化错误：got=%v want=%v", roots, want)
				}
			}
		} else {
			if len(roots) != 1 || roots[0] != "/" {
				t.Fatalf("Unix 根路径应归一化为 /：got=%v", roots)
			}
			if !underSharedRoot("/tmp/any-song.flac", roots) {
				t.Fatal("Unix 根共享目录应覆盖其下路径")
			}
		}
	})

	t.Run("共享根列表查询失败时回退环境变量", func(t *testing.T) {
		oldShared, oldEnv := getSharedFolders, authorizedPathEnv
		t.Cleanup(func() {
			getSharedFolders, authorizedPathEnv = oldShared, oldEnv
			resetACLGate(t)
		})
		getSharedFolders = func(context.Context) ([]string, error) { return nil, errors.New("api unavailable") }
		authorizedPathEnv = func() []string { return []string{root + string(os.PathSeparator)} }
		resetACLGate(t)

		roots, ok := sharedRootList(context.Background())
		want := filepath.ToSlash(filepath.Clean(root))
		if !ok || len(roots) != 1 || roots[0] != want {
			t.Fatalf("应回退到环境变量并归一化：got=%v want=[%s] ok=%v", roots, want, ok)
		}
	})

	t.Run("大小写变体与真实目录区分", func(t *testing.T) {
		upper := filepath.Join(root, "CaseAlbum")
		lower := filepath.Join(root, "casealbum")
		if err := os.MkdirAll(upper, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(lower, 0o755); err != nil {
			t.Fatal(err)
		}
		want := testSameFile(upper, lower)
		if got := underSharedRoot(filepath.Join(lower, "song.mp3"), []string{upper}); got != want {
			t.Fatalf("underSharedRoot 大小写变体 = %v, want %v", got, want)
		}
	})
}
