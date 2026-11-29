package store

import (
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// 损坏保护状态下，dbWrite 必须在执行回调之前拒绝；不能出现「内存已改、
// 磁盘没写」的假成功。
func TestDBWriteRejectsBeforeMutationWhenCorrupt(t *testing.T) {
	oldDB, oldFile, oldCorrupt := currentDB, dbFile, dbCorrupt.Load()
	defer func() {
		currentDB, dbFile = oldDB, oldFile
		dbCorrupt.Store(oldCorrupt)
	}()

	dbFile = filepath.Join(t.TempDir(), "tracks.json")
	currentDB = core.Obj{"tracks": core.Obj{}}
	dbCorrupt.Store(true)

	called := false
	err := dbWrite(func(db core.Obj) {
		called = true
		db["tracks"] = core.Obj{"should-not-exist": core.Obj{}}
	})
	if err == nil {
		t.Fatal("损坏保护状态下 dbWrite 必须返回错误")
	}
	if called {
		t.Fatal("损坏保护状态下不得执行写入回调")
	}
	if len(dbTracks(currentDB)) != 0 {
		t.Fatalf("损坏保护状态下内存曲库被改动：%v", currentDB["tracks"])
	}
}

// 正常状态下 dbWrite 成功落盘，并且写入的是锁内当前曲库，而不是锁外旧指针。
func TestDBWriteLandsOnCurrentDB(t *testing.T) {
	oldDB, oldFile, oldCorrupt := currentDB, dbFile, dbCorrupt.Load()
	defer func() {
		currentDB, dbFile = oldDB, oldFile
		dbCorrupt.Store(oldCorrupt)
	}()

	dbFile = filepath.Join(t.TempDir(), "tracks.json")
	currentDB = core.Obj{"tracks": core.Obj{}}
	dbCorrupt.Store(false)

	if err := dbWrite(func(db core.Obj) {
		if _, ok := db["tracks"].(core.Obj); !ok {
			db["tracks"] = core.Obj{}
		}
		db["tracks"].(core.Obj)["t1"] = core.Obj{"id": "t1"}
	}); err != nil {
		t.Fatalf("正常写库失败：%v", err)
	}
	if len(dbTracks(currentDB)) != 1 {
		t.Fatalf("写库后内存曲目数 = %d", len(dbTracks(currentDB)))
	}
}
