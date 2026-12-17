package scan

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestSkeletonStripsTracks(t *testing.T) {
	al := core.Obj{"id": "a1", "name": "专辑", "tracks": []interface{}{core.Obj{"id": "t1"}}}
	lib := core.Obj{
		"albums":  []core.Obj{al},
		"artists": []core.Obj{{"id": "ar1", "name": "歌手", "albums": []core.Obj{al}}},
	}
	sk := Skeleton(lib)
	albums := sk["albums"].([]core.Obj)
	if len(albums) != 1 {
		t.Fatalf("专辑数不对：%d", len(albums))
	}
	if _, ok := albums[0]["tracks"]; ok {
		t.Fatal("骨架里不应再有 tracks")
	}
	if core.Str(albums[0]["name"]) != "专辑" {
		t.Fatalf("专辑名丢了：%q", core.Str(albums[0]["name"]))
	}
	arts := sk["artists"].([]core.Obj)
	ab := arts[0]["albums"].([]core.Obj)
	if _, ok := ab[0]["tracks"]; ok {
		t.Fatal("artists 下的专辑也应去掉 tracks")
	}
	// 原始视图必须原样保留：缓存里那份是完整数据，别被骨架改坏。
	if _, ok := al["tracks"]; !ok {
		t.Fatal("Skeleton 不应修改传入的曲库视图")
	}
}

func TestAlbumByIDFindsFullAlbum(t *testing.T) {
	al := core.Obj{"id": "a1", "tracks": []interface{}{core.Obj{"id": "t1"}}}
	lib := core.Obj{"albums": []core.Obj{al}}
	got := AlbumByID(lib, "a1")
	if got == nil {
		t.Fatal("应找到专辑")
	}
	if _, ok := got["tracks"]; !ok {
		t.Fatal("按 id 取的应是带曲目的完整专辑")
	}
	if AlbumByID(lib, "nope") != nil {
		t.Fatal("不存在的 id 应返回 nil")
	}
}
