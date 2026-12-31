package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// SQLite 文件被外部删除/替换后，单条 DbChange 应自动用当前内存曲库 + 本次
// 变更整库重写恢复，而不是从此永久返回 ErrRepoReplaced；恢复后后续增量写正常。
func TestDbChangeRecoversAfterSQLiteExternalReplace(t *testing.T) {
	dir := withRepo(t, "sqlite")
	if err := DbChange(func(_ *model.Library, ch *Change) {
		ch.Tracks["a"] = &model.Track{ID: "a", Path: "/m/a.flac", Title: "A"}
	}); err != nil {
		t.Fatalf("写入初始曲目失败：%v", err)
	}
	sqlitePath := filepath.Join(dir, "tracks.sqlite")
	for _, p := range []string{sqlitePath, sqlitePath + "-wal", sqlitePath + "-shm"} {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			t.Fatalf("模拟外部删除库文件失败：%v", err)
		}
	}
	// 这次写入触发 ErrRepoReplaced，并应自动整库重写恢复。
	if err := DbChange(func(_ *model.Library, ch *Change) {
		ch.Tracks["b"] = &model.Track{ID: "b", Path: "/m/b.flac", Title: "B"}
	}); err != nil {
		t.Fatalf("外部替换后单条写应自动恢复：%v", err)
	}
	// 恢复后后续增量写必须继续成功。
	if err := DbChange(func(lib *model.Library, ch *Change) {
		tr := lib.Tracks["b"]
		tr.Title = "B 改"
		ch.Tracks["b"] = &tr
	}); err != nil {
		t.Fatalf("恢复后后续增量写失败：%v", err)
	}
	// 重新从磁盘加载确认整库内容保存下来了。
	ResetRepo()
	got := map[string]model.Track{}
	DbRead(func(lib *model.Library) {
		for _, tr := range lib.TrackList() {
			got[tr.ID] = tr
		}
	})
	if len(got) != 2 || got["a"].Title != "A" || got["b"].Title != "B 改" {
		t.Fatalf("恢复后磁盘曲库内容异常：%+v", got)
	}
}
