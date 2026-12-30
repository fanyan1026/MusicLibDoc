package repo

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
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
	oldTrack := map[string]any{"id": "keep", "path": "/music/keep.mp3"}
	currentDB = codec.LibraryFromObj(map[string]any{
		"updated": 1,
		"tracks": map[string]any{
			"keep": oldTrack,
			"old":  map[string]any{"id": "old"},
		},
		"albums": map[string]any{"a": map[string]any{"name": "album"}},
	})

	err := UpdateTracksChange(func(_ map[string]model.Track, ch *Change) {
		ch.DelTrack("old")
		ch.SetTrack("new", codec.TrackFromObj(map[string]any{"id": "new", "path": "/music/new.mp3"}))
	})
	if err != nil {
		t.Fatalf("UpdateTracksChange failed: %v", err)
	}
	tracks := currentDB.Tracks
	if _, ok := tracks["old"]; ok {
		t.Fatalf("old track not deleted: %v", tracks)
	}
	if _, ok := tracks["new"]; !ok {
		t.Fatalf("new track missing: %v", tracks)
	}
	if tracks["keep"].Path != "/music/keep.mp3" || core.Str(codec.Obj(tracks["keep"])["id"]) != "keep" {
		t.Fatalf("untouched track changed: %#v", codec.Obj(tracks["keep"]))
	}
	if _, ok := currentDB.Albums["a"]; !ok {
		t.Fatalf("albums table lost: %v", codec.Obj(currentDB))
	}
}

func TestUpdateTracksChangeRefusesWriteWhenCorrupt(t *testing.T) {
	withStoreTestState(t)
	before := codec.LibraryFromObj(map[string]any{"updated": 1, "tracks": map[string]any{"a": map[string]any{"id": "a"}}})
	currentDB = before
	dbCorrupt.Store(true)
	t.Cleanup(func() { dbCorrupt.Store(false) })

	err := UpdateTracksChange(func(_ map[string]model.Track, ch *Change) {
		ch.SetTrack("b", codec.TrackFromObj(map[string]any{"id": "b"}))
	})
	if err == nil {
		t.Fatal("损坏保护下 UpdateTracksChange 应返回错误")
	}
	if _, ok := currentDB.Tracks["b"]; ok {
		t.Fatalf("写被拒绝后 currentDB 被污染：%v", codec.Obj(currentDB))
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
			if len(db.Tracks) != 0 {
				t.Fatalf("结构异常时不应返回部分曲库：%v", codec.Obj(db))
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
	if _, ok := db.Tracks["x"]; !ok {
		t.Fatalf("valid track lost: %v", codec.Obj(db))
	}
}
