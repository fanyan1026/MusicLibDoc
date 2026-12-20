package store

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func withStoreTestState(t *testing.T) {
	t.Helper()
	oldDB, oldFile, oldCorrupt := currentDB, dbFile, dbCorrupt.Load()
	// TempDir() 必须在 Cleanup 之前调用：t.Cleanup 是后进先出，
	// 这样关闭 SQLite 连接的清理会先于临时目录删除执行（Windows 上句柄不释放就无法 unlink）。
	dir := t.TempDir()
	t.Cleanup(func() {
		currentDB, dbFile = oldDB, oldFile
		dbCorrupt.Store(oldCorrupt)
		ResetRepo()
	})
	dbFile = filepath.Join(dir, "tracks.json")
	dbCorrupt.Store(false)
}

func TestUpdateTracksChangeOnlyReplacesTracksTable(t *testing.T) {
	withStoreTestState(t)
	oldTrack := core.Obj{"id": "keep", "path": "/music/keep.mp3"}
	currentDB = core.Obj{
		"updated": 1,
		"tracks": core.Obj{
			"keep": oldTrack,
			"old":  core.Obj{"id": "old"},
		},
		"albums": core.Obj{"a": core.Obj{"name": "album"}},
	}

	err := UpdateTracksChange(func(_ core.Obj, ch *Change) {
		ch.DelTrack("old")
		ch.SetTrack("new", core.Obj{"id": "new", "path": "/music/new.mp3"})
	})
	if err != nil {
		t.Fatalf("UpdateTracksChange failed: %v", err)
	}
	tracks := core.Obj(currentDB["tracks"].(core.Obj))
	if _, ok := tracks["old"]; ok {
		t.Fatalf("old track not deleted: %v", tracks)
	}
	if tracks["new"] == nil {
		t.Fatalf("new track missing: %v", tracks)
	}
	if reflect.ValueOf(tracks["keep"]).Pointer() != reflect.ValueOf(oldTrack).Pointer() {
		t.Fatalf("untouched track should stay shared/read-only")
	}
	if currentDB["albums"].(core.Obj)["a"] == nil {
		t.Fatalf("albums table lost: %v", currentDB)
	}
}

func TestUpdateTracksChangeRefusesWriteWhenCorrupt(t *testing.T) {
	withStoreTestState(t)
	before := core.Obj{"updated": 1, "tracks": core.Obj{"a": core.Obj{"id": "a"}}}
	currentDB = before
	dbCorrupt.Store(true)
	t.Cleanup(func() { dbCorrupt.Store(false) })

	err := UpdateTracksChange(func(_ core.Obj, ch *Change) {
		ch.SetTrack("b", core.Obj{"id": "b"})
	})
	if err == nil {
		t.Fatal("损坏保护下 UpdateTracksChange 应返回错误")
	}
	if _, ok := currentDB["tracks"].(core.Obj)["b"]; ok {
		t.Fatalf("写被拒绝后 currentDB 被污染：%v", currentDB)
	}
}

func TestLoadDBRejectsWrongTopLevelTypes(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"albums-array", `{"updated":1,"tracks":{},"albums":[]}`},
		{"album_meta-string", `{"updated":1,"tracks":{},"album_meta":"legacy"}`},
		{"orphans-object", `{"updated":1,"tracks":{},"orphans":{}}`},
		{"track-value-string", `{"updated":1,"tracks":{"bad":"not-an-object"}}`},
		{"track-value-array", `{"updated":1,"tracks":{"bad":[]}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withStoreTestState(t)
			if err := os.WriteFile(dbFile, []byte(tc.body), 0o644); err != nil {
				t.Fatal(err)
			}
			db := loadDB()
			if DBCorrupt() != true {
				t.Fatalf("loadDB 应进入写保护")
			}
			if len(DbTracks(db)) != 0 {
				t.Fatalf("结构异常时不应返回部分曲库：%v", db)
			}
		})
	}
}

func TestLoadDBKeepsValidTopLevelTypes(t *testing.T) {
	withStoreTestState(t)
	body := `{"updated":1,"tracks":{"x":{"id":"x"}},"albums":{},"album_meta":{},"orphans":[]}`
	if err := os.WriteFile(dbFile, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	db := loadDB()
	if DBCorrupt() {
		t.Fatalf("合法曲库不应进入写保护")
	}
	if _, ok := DbTracks(db)["x"]; !ok {
		t.Fatalf("valid track lost: %v", db)
	}
}
