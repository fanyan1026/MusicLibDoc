package albummeta

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 取消匹配要同时清理新格式 albums 与旧格式 album_meta，避免取消后
// 旧库残留又被 LoadAlbumMeta 读回来，导致专辑仍是「已选版本」。
func TestDeleteAlbumMetaClearsBothFormats(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	meta := func() Obj {
		return Obj{"id": "371555", "source": "网易云", "name": "Forever 新歌+精选", "manual": true, "state": "auto"}
	}

	if err := SaveAlbumMeta("aid-cd1", meta()); err != nil {
		t.Fatal(err)
	}
	if err := SaveAlbumMeta("aid-cd2", meta()); err != nil {
		t.Fatal(err)
	}
	if got := len(LoadAlbumMeta()); got != 2 {
		t.Fatalf("准备数据失败，期望 2 条，实际 %d", got)
	}

	// 取消其中一张（合并场景会传多个 id）。
	if err := DeleteAlbumMeta("aid-cd1", "aid-cd2"); err != nil {
		t.Fatal(err)
	}
	got := LoadAlbumMeta()
	if _, ok := got["aid-cd1"]; ok {
		t.Fatal("aid-cd1 的匹配未清除")
	}
	if _, ok := got["aid-cd2"]; ok {
		t.Fatal("aid-cd2 的匹配未清除")
	}

	// 旧格式 album_meta 也要清掉。
	store.DbChange(func(_ *model.Library, ch *store.Change) {
		ch.SetAlbumMeta("aid-old", model.AlbumFromObj(core.Obj{"id": "1"}))
	})
	if err := DeleteAlbumMeta("aid-old"); err != nil {
		t.Fatal(err)
	}
	if _, ok := LoadAlbumMeta()["aid-old"]; ok {
		t.Fatal("旧格式 album_meta 的匹配未清除")
	}
}
