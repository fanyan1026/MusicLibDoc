package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestDBWriteRollsBackOnSaveFailure(t *testing.T) {
	oldDB, oldFile, oldCorrupt := currentDB, dbFile, dbCorrupt.Load()
	t.Cleanup(func() {
		currentDB, dbFile = oldDB, oldFile
		dbCorrupt.Store(oldCorrupt)
		ResetRepo()
	})
	dbFile = filepath.Join(t.TempDir(), "missing-parent", "tracks.json")
	currentDB = core.Obj{"tracks": core.Obj{
		"a": core.Obj{"id": "a", "manual": core.Obj{"keep": true}},
	}}
	dbCorrupt.Store(false)

	err := DbWrite(func(db core.Obj) {
		tr := DbTracks(db)["a"].(core.Obj)
		tr["manual"] = core.Obj{"changed": true}
		DbTracks(db)["b"] = core.Obj{"id": "b"}
	})
	if err == nil {
		t.Fatal("写盘失败时 dbWrite 应返回错误")
	}
	if len(DbTracks(currentDB)) != 1 {
		t.Fatalf("写盘失败后内存曲库被新增了曲目：%v", DbTracks(currentDB))
	}
	tr := DbTracks(currentDB)["a"].(core.Obj)
	if _, changed := tr["manual"].(core.Obj)["changed"]; changed {
		t.Fatalf("写盘失败后内存曲库仍保留本次修改：%v", tr["manual"])
	}
	if keep := tr["manual"].(core.Obj)["keep"]; keep != true {
		t.Fatalf("写盘失败后原始曲目字段丢失：%v", tr["manual"])
	}
}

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
