package main

// --data-dir 落盘：建目录并把 TRIM_PKGVAR 覆盖成它。以前只在真启动时跑到，
// 这里直接调，确认目录建得出来、环境变量也跟着改。

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPrepareDataDirCreatesAndExports(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "custom", "data")
	t.Setenv("TRIM_PKGVAR", "/old/path")
	prepareDataDir(dir)
	if v := os.Getenv("TRIM_PKGVAR"); v != dir {
		t.Fatalf("环境变量没覆盖成新目录：%q", v)
	}
	if fi, err := os.Stat(dir); err != nil || fi.IsDir() == false {
		t.Fatalf("数据目录没建出来：%v", err)
	}
}

func TestPrepareDataDirEmptyIsNoop(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", "/keep/me")
	prepareDataDir("")
	if v := os.Getenv("TRIM_PKGVAR"); v != "/keep/me" {
		t.Fatalf("空参数不该改环境变量：%q", v)
	}
}
