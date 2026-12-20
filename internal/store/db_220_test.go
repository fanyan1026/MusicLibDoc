package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDBCorruptWhenTracksNotObject(t *testing.T) {
	oldDB, oldFile, oldCorrupt := currentDB, dbFile, dbCorrupt.Load()
	t.Cleanup(func() {
		currentDB, dbFile = oldDB, oldFile
		dbCorrupt.Store(oldCorrupt)
		ResetRepo()
	})
	dir := t.TempDir()
	dbFile = filepath.Join(dir, "tracks.json")
	if err := os.WriteFile(dbFile, []byte(`{"tracks":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	currentDB = nil
	dbCorrupt.Store(false)

	got := loadDB()
	if !dbCorrupt.Load() {
		t.Fatal("tracks 不是对象时应进入损坏保护")
	}
	if len(DbTracks(got)) != 0 {
		t.Fatalf("损坏曲库不应返回曲目：%v", got["tracks"])
	}
	if _, err := os.Stat(dbFile); !os.IsNotExist(err) {
		t.Fatalf("损坏曲库应被改名留档，原文件仍存在：%v", err)
	}
	matches, _ := filepath.Glob(dbFile + ".corrupt-*")
	if len(matches) == 0 {
		t.Fatal("没有找到 tracks.json.corrupt-* 留档文件")
	}
	for _, m := range matches {
		_ = os.Remove(m)
	}
}
