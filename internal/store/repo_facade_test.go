package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

// OpenRepo 门面按显式路径打开仓储实现，不依赖当前数据目录。
func TestOpenRepoFacadeLoadsAndSavesExplicitPath(t *testing.T) {
	t.Setenv("MUSICLIB_STORE", "json")
	dir := t.TempDir()
	path := filepath.Join(dir, "tracks.json")
	r := OpenRepo(path)
	if r.Name() != "json" {
		t.Fatalf("JSON 回退模式应构造 json 实现，实际 %s", r.Name())
	}
	lib := codec.LibraryFromObj(map[string]any{
		"tracks":     map[string]any{"a": map[string]any{"id": "a", "title": "歌"}},
		"albums":     map[string]any{},
		"album_meta": map[string]any{},
	})
	if err := r.Save(nil, lib); err != nil {
		t.Fatalf("保存失败：%v", err)
	}
	got, err := r.Load()
	if err != nil {
		t.Fatalf("读取失败：%v", err)
	}
	if got.Tracks["a"].Title != "歌" {
		t.Fatalf("读回曲目不符：%+v", got.Tracks["a"])
	}
	if err := r.Close(); err != nil {
		t.Fatalf("关闭失败：%v", err)
	}
}

func TestRepairLibraryDBMissingFile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	InitPathsForTest()
	if _, _, err := RepairLibraryDB(); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("曲库数据库不存在时应给出明确错误，实际 %v", err)
	}
}

// withRepo 在 store 包测试里切换当前曲库路径与存储模式，供缓存集成测试使用。
func withRepo(t *testing.T, mode string) string {
	t.Helper()
	oldMode := os.Getenv("MUSICLIB_STORE")
	if mode == "" {
		_ = os.Unsetenv("MUSICLIB_STORE")
	} else {
		_ = os.Setenv("MUSICLIB_STORE", mode)
	}
	dir := t.TempDir()
	oldFile := dbFile
	dbFile = filepath.Join(dir, "tracks.json")
	ResetRepo()
	t.Cleanup(func() {
		ResetRepo()
		dbFile = oldFile
		if oldMode == "" {
			_ = os.Unsetenv("MUSICLIB_STORE")
		} else {
			_ = os.Setenv("MUSICLIB_STORE", oldMode)
		}
	})
	return dir
}
