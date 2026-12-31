package repo

import (
	"errors"
	"os"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func seedThreeTracks() *model.Library {
	return codec.LibraryFromObj(map[string]any{
		"tracks": map[string]any{
			"a": map[string]any{"id": "a", "path": "/m/a.flac", "title": "A"},
			"b": map[string]any{"id": "b", "path": "/m/b.flac", "title": "B"},
			"c": map[string]any{"id": "c", "path": "/m/c.flac", "title": "C"},
		},
	})
}

func removeSQLiteFiles(t *testing.T, path string) {
	t.Helper()
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("删除库文件 %s 失败: %v", p, err)
		}
	}
}

func TestSqliteSaveRewritesAllAfterExternalDelete(t *testing.T) {
	r := &sqliteRepo{path: t.TempDir() + "/tracks.sqlite", jsonPath: t.TempDir() + "/tracks.json"}
	seed := seedThreeTracks()
	if err := r.Save(nil, seed); err != nil {
		t.Fatalf("写入初始曲库失败: %v", err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	removeSQLiteFiles(t, r.path)

	next := seed.Clone()
	tr := next.Tracks["a"]
	tr.Title = "A 改"
	next.Tracks["a"] = tr
	if err := r.Save(seed, next); err != nil {
		t.Fatalf("库被外部删除后整库保存失败: %v", err)
	}
	got, err := r.Load()
	if err != nil {
		t.Fatalf("回读失败: %v", err)
	}
	if len(got.Tracks) != 3 {
		t.Fatalf("外部删除后的单条写应整库重写保留 3 行，实际 %d 行: %+v", len(got.Tracks), got.Tracks)
	}
	if got.Tracks["a"].Title != "A 改" || got.Tracks["b"].Title != "B" {
		t.Fatalf("曲目内容异常: %+v", got.Tracks)
	}
}

func TestSqliteSaveChangeRejectedAfterExternalReplace(t *testing.T) {
	r := &sqliteRepo{path: t.TempDir() + "/tracks.sqlite", jsonPath: t.TempDir() + "/tracks.json"}
	seed := seedThreeTracks()
	if err := r.Save(nil, seed); err != nil {
		t.Fatalf("写入初始曲库失败: %v", err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	removeSQLiteFiles(t, r.path)

	err := r.SaveChange(seed, &Change{Tracks: map[string]*model.Track{
		"a": {ID: "a", Path: "/m/a.flac", Title: "A 改"},
	}})
	if !errors.Is(err, ErrRepoReplaced) {
		t.Fatalf("外部替换后增量写应被拒绝，实际: %v", err)
	}
	// 整库 Save 仍可修复并解除保护。
	if err := r.Save(seed, seed); err != nil {
		t.Fatalf("整库重写失败: %v", err)
	}
	if err := r.SaveChange(seed, &Change{Tracks: map[string]*model.Track{
		"a": {ID: "a", Path: "/m/a.flac", Title: "A 改"},
	}}); err != nil {
		t.Fatalf("整库重写后增量写应恢复: %v", err)
	}
}
