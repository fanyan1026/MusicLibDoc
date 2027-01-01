package store

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestRescanPendingDirsRoundTrip(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	InitPathsForTest()

	if got := LoadRescanPendingDirs(); len(got) != 0 {
		t.Fatalf("初始应无待补扫提示，实际 %v", got)
	}
	dirs := []string{filepath.Join("vol", "lib", "专辑A"), filepath.Join("vol", "lib", "专辑B")}
	if err := SaveRescanPendingDirs(dirs); err != nil {
		t.Fatalf("保存待补扫目录失败：%v", err)
	}
	if got := LoadRescanPendingDirs(); !reflect.DeepEqual(got, dirs) {
		t.Fatalf("读回不一致：want %v, got %v", dirs, got)
	}
	if err := SaveRescanPendingDirs(nil); err != nil {
		t.Fatalf("清空待补扫目录失败：%v", err)
	}
	if _, err := os.Stat(rescanPendingFile()); !os.IsNotExist(err) {
		t.Fatalf("空队列应删除提示文件，stat err=%v", err)
	}
}

func TestLoadRescanPendingDirsIgnoresCorruptFile(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	InitPathsForTest()
	if err := os.WriteFile(rescanPendingFile(), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := LoadRescanPendingDirs(); len(got) != 0 {
		t.Fatalf("损坏提示文件应按空队列处理，实际 %v", got)
	}
}
