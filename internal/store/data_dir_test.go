package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureDataDirCreatesDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "data")
	t.Setenv("TRIM_PKGVAR", dir)
	InitPathsForTest()
	if err := EnsureDataDir(); err != nil {
		t.Fatalf("创建数据目录应成功：%v", err)
	}
	fi, err := os.Stat(dir)
	if err != nil || !fi.IsDir() {
		t.Fatalf("数据目录未创建：%v", err)
	}
}
