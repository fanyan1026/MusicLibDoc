package jobs

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 扫描提交不能拿启动快照覆盖/删除扫描期间并发写入的 albums。
// 旧表 album_meta 只在目标 id 不在新表时补迁，同 id 保留新表记录。
func TestChangeScanAlbumsPreservesConcurrentWritesAndMigratesLegacy(t *testing.T) {
	cur := &model.Library{
		Albums: map[string]model.Album{
			"kept":  codec.AlbumFromObj(map[string]any{"name": "并发修改"}),
			"added": codec.AlbumFromObj(map[string]any{"name": "扫描期间新增"}),
		},
		AlbumMeta: map[string]model.Album{
			"legacy": codec.AlbumFromObj(map[string]any{"name": "旧表独有"}),
			"kept":   codec.AlbumFromObj(map[string]any{"name": "旧表同 id"}),
		},
	}
	// next 是扫描启动时的快照：kept 还是旧值，且没有 added。
	next := &model.Library{Albums: map[string]model.Album{
		"kept": codec.AlbumFromObj(map[string]any{"name": "扫描启动旧值"}),
	}}
	ch := &store.Change{}
	changeScanAlbums(cur, next, ch)
	if ch.Albums["kept"] != nil {
		t.Fatal("不应把快照旧值写回并发修改过的专辑")
	}
	if ch.Albums["added"] != nil {
		t.Fatal("不应删除扫描期间新增的专辑元数据")
	}
	if ch.Albums["legacy"] == nil {
		t.Fatal("旧表独有条目应迁入新表")
	}
	if !ch.DropTables["album_meta"] {
		t.Fatal("旧表迁完后应清掉 album_meta")
	}

	// 没有旧表数据时，扫描提交不应改动 albums 表。
	clean := &store.Change{}
	changeScanAlbums(&model.Library{Albums: map[string]model.Album{
		"added": codec.AlbumFromObj(map[string]any{"name": "新增"}),
	}}, next, clean)
	if len(clean.Albums) != 0 || len(clean.DropTables) != 0 {
		t.Fatalf("无旧表数据时扫描不应写 albums：albums=%v drop=%v", clean.Albums, clean.DropTables)
	}
}
