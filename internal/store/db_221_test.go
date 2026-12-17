package store

import (
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestDBWriteMissingTracksDoesNotMutateCurrentOnFailure(t *testing.T) {
	oldDB, oldFile, oldCorrupt := currentDB, dbFile, dbCorrupt.Load()
	t.Cleanup(func() {
		currentDB, dbFile = oldDB, oldFile
		dbCorrupt.Store(oldCorrupt)
		ResetRepo()
	})
	dbFile = filepath.Join(t.TempDir(), "missing-parent", "tracks.json")
	currentDB = core.Obj{"updated": 1}
	dbCorrupt.Store(false)

	err := DbWrite(func(db core.Obj) {
		DbTracks(db)["a"] = core.Obj{"id": "a"}
	})
	if err == nil {
		t.Fatal("写盘失败时 dbWrite 应返回错误")
	}
	if _, ok := currentDB["tracks"]; ok {
		t.Fatalf("写盘失败后 currentDB 被塞入了 tracks 字段：%v", currentDB)
	}
}
