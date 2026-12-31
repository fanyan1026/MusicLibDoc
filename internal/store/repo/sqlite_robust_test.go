package repo

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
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
	db := codec.LibraryFromObj(map[string]any{"updated": 1, "tracks": map[string]any{"t1": map[string]any{"id": "t1", "path": "/m/a.flac"}}})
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
	db2 := codec.LibraryFromObj(map[string]any{"updated": 2, "tracks": map[string]any{"t2": map[string]any{"id": "t2", "path": "/m/b.flac"}}})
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

func TestBackupCorruptBackToBackUnique(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tracks.sqlite")
	r := &sqliteRepo{path: path, jsonPath: filepath.Join(dir, "tracks.json")}
	if err := os.WriteFile(path, []byte("bad-1"), 0o600); err != nil {
		t.Fatal(err)
	}
	bak1, err := r.BackupCorrupt()
	if err != nil {
		t.Fatalf("首次损坏留档失败：%v", err)
	}
	if err := os.WriteFile(path, []byte("bad-2"), 0o600); err != nil {
		t.Fatal(err)
	}
	bak2, err := r.BackupCorrupt()
	if err != nil {
		t.Fatalf("同秒二次损坏留档失败：%v", err)
	}
	if bak1 == bak2 {
		t.Fatalf("两次留档名不能相同：%s", bak1)
	}
	for _, bak := range []string{bak1, bak2} {
		if _, err := os.Stat(bak); err != nil {
			t.Fatalf("留档文件不存在 %s：%v", bak, err)
		}
	}
}

// 回归：外部删除/截断库文件后，ready 缓存不能让后续写入跳过建表。
func TestSqliteExternalDeleteRebuildsSchema(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tracks.sqlite")
	r := &sqliteRepo{path: path, jsonPath: filepath.Join(dir, "tracks.json")}
	first := codec.LibraryFromObj(map[string]any{"updated": 1, "tracks": map[string]any{"t1": map[string]any{"id": "t1", "path": "/m/a.flac"}}})
	if err := r.Save(nil, first); err != nil {
		t.Fatalf("首次保存失败：%v", err)
	}
	if _, err := r.Load(); err != nil {
		t.Fatalf("首次读取失败：%v", err)
	}
	// Load 用完即关连接，但 ready 仍为 true。此时外部删除库文件再保存。
	for _, suffix := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(path + suffix)
	}
	second := codec.LibraryFromObj(map[string]any{"updated": 2, "tracks": map[string]any{"t2": map[string]any{"id": "t2", "path": "/m/b.flac"}}})
	if err := r.Save(nil, second); err != nil {
		t.Fatalf("外部删除后保存失败（schema 未重建）：%v", err)
	}
	got, err := r.Load()
	if err != nil {
		t.Fatalf("重建后读取失败：%v", err)
	}
	if _, ok := got.Tracks["t2"]; !ok {
		t.Fatal("重建后的新库应包含刚写入的记录")
	}

	// 替换成 0 字节文件同样应自愈，不能落进 no such table。
	if err := r.Save(nil, first); err != nil {
		t.Fatalf("再次保存失败：%v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(path + "-wal")
	_ = os.Remove(path + "-shm")
	// 替换成 0 字节文件后，增量写必须识别为外部重建并拒绝，不能把旧库悄悄写残；
	// 随后的整库重写应重建 schema 与数据。
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.SaveChange(second, &Change{
		Tracks: map[string]*model.Track{"t3": {ID: "t3", Path: "/m/c.flac"}},
	}); !errors.Is(err, ErrRepoReplaced) {
		t.Fatalf("0 字节库替换后增量写应返回 ErrRepoReplaced，实际：%v", err)
	}
	if err := r.Save(nil, second); err != nil {
		t.Fatalf("0 字节库替换后整库重写失败：%v", err)
	}
	got2, err := r.Load()
	if err != nil {
		t.Fatalf("0 字节库重建后读取失败：%v", err)
	}
	if _, ok := got2.Tracks["t2"]; !ok {
		t.Fatal("整库重建后应包含重写的数据")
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

func TestSqliteReadErrorClassifiesCorrupt(t *testing.T) {
	corrupt := sqliteReadError(errors.New("database disk image is malformed"))
	if corrupt == nil || !errors.Is(corrupt, ErrRepoCorrupt) || errors.Is(corrupt, ErrRepoReadFail) {
		t.Fatalf("页损坏应归类为 ErrRepoCorrupt：%v", corrupt)
	}
	locked := sqliteReadError(errors.New("database is locked"))
	if locked == nil || !errors.Is(locked, ErrRepoReadFail) || errors.Is(locked, ErrRepoCorrupt) {
		t.Fatalf("锁冲突应保持 ErrRepoReadFail：%v", locked)
	}
}

func TestSqlitePostOpenPageCorruptionIsRepoCorrupt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tracks.sqlite")
	r := &sqliteRepo{path: path, jsonPath: filepath.Join(dir, "tracks.json")}
	tracks := map[string]any{}
	for i := 0; i < 60; i++ {
		id := fmt.Sprintf("t%03d", i)
		tracks[id] = map[string]any{
			"id": id, "path": fmt.Sprintf("/music/album/%s.flac", id),
			"title": strings.Repeat("长标题", 300),
		}
	}
	if err := r.Save(nil, codec.LibraryFromObj(map[string]any{"tracks": tracks})); err != nil {
		t.Fatalf("写入测试库失败：%v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) <= 4096 {
		t.Fatalf("测试库太小，无法制造后续页损坏：%d", len(raw))
	}
	// 保留第 1 页（SQLite 头与结构），破坏后续数据页，模拟打开后读页损坏。
	for i := 4096; i < len(raw); i++ {
		raw[i] = 0xA5
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(path + "-wal")
	_ = os.Remove(path + "-shm")
	r2 := &sqliteRepo{path: path, jsonPath: filepath.Join(dir, "tracks.json")}
	if _, err := r2.Load(); err == nil {
		t.Fatal("损坏页应返回错误")
	} else if !errors.Is(err, ErrRepoCorrupt) {
		t.Fatalf("打开后页损坏应归类为 ErrRepoCorrupt，实际 %v", err)
	}
}
