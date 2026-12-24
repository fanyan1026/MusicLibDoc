package organize

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPruneEmptyDirsStopsAtRootAndNonEmpty(t *testing.T) {
	root := t.TempDir()
	empty := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	PruneEmptyDirs(empty, root)
	if _, err := os.Stat(filepath.Join(root, "a")); !os.IsNotExist(err) {
		t.Fatalf("空目录应被清理到根下：%v", err)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("根目录本身不能被删：%v", err)
	}

	kept := filepath.Join(root, "c", "d")
	if err := os.MkdirAll(kept, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "c", "keep.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	PruneEmptyDirs(kept, root)
	if _, err := os.Stat(kept); !os.IsNotExist(err) {
		t.Fatalf("子空目录应被清理：%v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "c")); err != nil {
		t.Fatalf("非空父目录不能删：%v", err)
	}

	// 根外目录绝不触碰。
	outside := t.TempDir()
	PruneEmptyDirs(outside, root)
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("根外目录不应被清理：%v", err)
	}
}

// Windows 上根路径与待清理目录大小写写法不同（盘符或目录名）时，
// 仍应认作在根内并清理空目录。
func TestPruneEmptyDirsCaseInsensitiveRootOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("仅 Windows 大小写不敏感")
	}
	root := t.TempDir()
	empty := filepath.Join(root, "Album", "Disc1")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	alias := strings.ToUpper(root)
	PruneEmptyDirs(filepath.Join(alias, "ALBUM", "DISC1"), alias)
	if _, err := os.Stat(filepath.Join(root, "Album")); !os.IsNotExist(err) {
		t.Fatalf("大小写别名路径应同样清理空目录：%v", err)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("根目录本身不能被删：%v", err)
	}
}
