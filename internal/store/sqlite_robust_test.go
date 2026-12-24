package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// 回归：忙/权限/只读这类打不开数据库的错误不能当成「文件损坏」，
// 否则上层会把健康曲库改名留档，整库进入写保护。
func TestSqliteOpenFailureIsNotCorrupt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tracks.sqlite")
	// 把库路径占成目录：SQLite 打不开，但文件本身没坏。
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	r := &sqliteRepo{path: path, jsonPath: filepath.Join(dir, "tracks.json")}
	_, err := r.Load()
	if err == nil {
		t.Fatal("库路径不可用时应返回错误")
	}
	if errors.Is(err, ErrRepoCorrupt) {
		t.Fatalf("不能误判为损坏：%v", err)
	}
	if !errors.Is(err, ErrRepoReadFail) {
		t.Fatalf("应归为读取失败：%v", err)
	}
}

// 回归：损坏库改名留档后必须重置 ready，否则新建的空库跳过建表，
// 保存时报 no such table，只能重启进程恢复。
func TestBackupCorruptResetsReadyForNewDB(t *testing.T) {
	dir := t.TempDir()
	r := &sqliteRepo{path: filepath.Join(dir, "tracks.sqlite"), jsonPath: filepath.Join(dir, "tracks.json")}
	db := model.LibraryFromObj(map[string]any{"updated": 1, "tracks": map[string]any{"t1": map[string]any{"id": "t1", "path": "/m/a.flac"}}})
	if err := r.Save(nil, db); err != nil {
		t.Fatalf("首次保存失败：%v", err)
	}
	if !r.ready.Load() {
		t.Fatal("首次保存后 ready 应为 true")
	}
	if _, err := r.BackupCorrupt(); err != nil {
		t.Fatalf("备份损坏库失败：%v", err)
	}
	if r.ready.Load() {
		t.Fatal("备份坏库后 ready 必须重置，保证新库重新建表")
	}
	db2 := model.LibraryFromObj(map[string]any{"updated": 2, "tracks": map[string]any{"t2": map[string]any{"id": "t2", "path": "/m/b.flac"}}})
	if err := r.Save(nil, db2); err != nil {
		t.Fatalf("新建空库保存失败（表没重建）：%v", err)
	}
	got, err := r.Load()
	if err != nil {
		t.Fatalf("重新读取失败：%v", err)
	}
	if _, ok := got.Tracks["t2"]; !ok {
		t.Fatal("新库应读到刚写入的记录")
	}
}

// 迁移失败清理必须连 -wal/-shm 一起移除，残留 WAL 会在下次打开时被重放。
func TestRemoveFailedMigrationFilesCleansSidecars(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tracks.sqlite")
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r := &sqliteRepo{path: path, jsonPath: filepath.Join(dir, "tracks.json")}
	r.removeFailedMigrationFiles()
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("迁移失败残留文件未清理：%s (err=%v)", p, err)
		}
	}
}
