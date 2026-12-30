package albummeta

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 取消匹配要同时清理新格式 albums 与旧格式 album_meta，避免取消后
// 旧库残留又被 LoadAlbumMeta 读回来，导致专辑仍是「已选版本」。
func TestSaveAlbumMetaTypedFieldsRoundTrip(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	meta := model.Album{
		Name: "晴天", Artist: "周杰伦", Year: 2003, Source: "netease", PlatformID: "42", Manual: true,
		Extra: map[string]any{
			"state": "auto",
			"songs": []any{map[string]any{"title": "晴天"}},
		},
	}
	if err := SaveAlbumMeta("aid-typed", meta); err != nil {
		t.Fatal(err)
	}
	if meta.UpdatedAt != 0 {
		t.Fatalf("SaveAlbumMeta 不应回写调用方记录：ts=%d", meta.UpdatedAt)
	}
	got, ok := LoadAlbumMeta()["aid-typed"]
	if !ok {
		t.Fatal("保存的专辑元数据未读回")
	}
	if got.Name != "晴天" || got.Artist != "周杰伦" || got.Year != 2003 || got.Source != "netease" ||
		got.PlatformID != "42" || !got.Manual || got.UpdatedAt == 0 {
		t.Fatalf("类型化字段往返错误：%+v", got)
	}
	obj := codec.Obj(got)
	if core.Str(obj["state"]) != "auto" {
		t.Fatalf("动态字段丢失：%#v", obj)
	}
	if songs, _ := obj["songs"].([]any); len(songs) != 1 {
		t.Fatalf("songs 未保留：%#v", obj["songs"])
	}
}

func TestDeleteAlbumMetaClearsBothFormats(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	meta := func() model.Album {
		return model.Album{
			Name: "Forever 新歌+精选", Source: "网易云", PlatformID: "371555", Manual: true,
			Extra: map[string]any{"state": "auto"},
		}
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
		ch.SetAlbumMeta("aid-old", codec.AlbumFromObj(map[string]any{"id": "1"}))
	})
	if err := DeleteAlbumMeta("aid-old"); err != nil {
		t.Fatal(err)
	}
	if _, ok := LoadAlbumMeta()["aid-old"]; ok {
		t.Fatal("旧格式 album_meta 的匹配未清除")
	}
}

// 新表 albums 非空时，旧表 album_meta 里的其余条目也不能被忽略；同 id 以新表为准。
func TestLoadAlbumMetaMergesLegacyAndNewTables(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	if err := store.DbChange(func(_ *model.Library, ch *store.Change) {
		ch.SetAlbumMeta("legacy-only", codec.AlbumFromObj(map[string]any{"name": "旧专辑", "id": "old"}))
		ch.SetAlbumMeta("both", codec.AlbumFromObj(map[string]any{"name": "旧版"}))
		ch.SetAlbum("new-only", codec.AlbumFromObj(map[string]any{"name": "新专辑"}))
		ch.SetAlbum("both", codec.AlbumFromObj(map[string]any{"name": "新版"}))
	}); err != nil {
		t.Fatal(err)
	}
	got := LoadAlbumMeta()
	if _, ok := got["legacy-only"]; !ok {
		t.Fatal("新表非空时旧表独有条目应能读到")
	}
	if _, ok := got["new-only"]; !ok {
		t.Fatal("新表条目丢失")
	}
	if got["both"].Name != "新版" {
		t.Fatalf("同 id 应保留新表较新记录，实际 %v", got["both"])
	}
}
