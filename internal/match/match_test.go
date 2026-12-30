package match

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func TestAlbumMetaFor(t *testing.T) {
	if got := AlbumMetaFor(nil, "a"); got.ID != "" || got.Name != "" {
		t.Fatalf("nil 专辑表应返回空 AlbumMeta：%#v", got)
	}
	if got := AlbumMetaFor(map[string]model.Album{"a": {}}, ""); got.Name != "" {
		t.Fatal("空 albumID 应返回空 AlbumMeta")
	}
	meta := map[string]model.Album{"a": {Name: "Album"}}
	if got := AlbumMetaFor(meta, "a"); got.Name != "Album" {
		t.Fatalf("应返回对应专辑：%#v", got)
	}
}

func TestMetaTrusted(t *testing.T) {
	cases := []struct {
		name string
		meta AlbumMeta
		want bool
	}{
		{"无曲目表", AlbumMeta{State: "auto"}, false},
		{"自动匹配", AlbumMeta{Songs: []string{"a"}, State: "auto"}, true},
		{"自动版本", AlbumMeta{Songs: []string{"a"}, State: "auto_version"}, true},
		{"人工确认", AlbumMeta{Songs: []string{"a"}, Manual: true}, true},
		{"普通状态", AlbumMeta{Songs: []string{"a"}, State: "bad"}, false},
	}
	for _, c := range cases {
		if got := metaTrusted(c.meta); got != c.want {
			t.Errorf("%s: metaTrusted=%v，应为 %v", c.name, got, c.want)
		}
	}
}

func TestSlotForTrackWithoutMeta(t *testing.T) {
	if got := SlotForTrack(model.Track{AlbumID: "a"}, nil); got != nil {
		t.Fatalf("无专辑表时槽位应为 nil：%#v", got)
	}
	if got := SlotForTrack(model.Track{}, map[string]model.Album{"a": {}}); got != nil {
		t.Fatalf("无 album_id 时槽位应为 nil：%#v", got)
	}
	meta := map[string]model.Album{"a": {Extra: map[string]any{"songs": []interface{}{"x"}}}}
	if got := SlotForTrack(model.Track{AlbumID: "a"}, meta); got != nil {
		t.Fatalf("未 trusted 的专辑不应给槽位：%#v", got)
	}
}

func TestAlbumPerfectWithoutData(t *testing.T) {
	if AlbumPerfect(model.Track{}, nil) {
		t.Fatal("空记录不应判为完美专辑")
	}
	if AlbumPerfect(model.Track{AlbumID: "a"}, map[string]model.Album{"a": {}}) {
		t.Fatal("空专辑元数据不应判为完美专辑")
	}
}

func TestPickLogNil(t *testing.T) {
	emit := pickLog(nil)
	emit("warn", "不应 panic")
	if got := pickLog(func(string, string) {}); got == nil {
		t.Fatal("非 nil 日志函数应原样返回")
	}
}

func TestAlbumMetaForExtractsLegacyExtraFields(t *testing.T) {
	a := codec.AlbumFromObj(map[string]any{
		"id": "100", "source": "网易云", "name": "Album", "artist": "Artist", "manual": true,
		"state":      "auto",
		"songs":      []interface{}{"a", "b"},
		"songs_meta": []interface{}{map[string]any{"id": "s1", "name": "a", "duration": 201.5}},
	})
	got := AlbumMetaFor(map[string]model.Album{"x": a}, "x")
	if got.ID != "100" || got.Source != "网易云" || got.Name != "Album" || got.Artist != "Artist" || !got.Manual {
		t.Fatalf("应提取专辑基础字段：%#v", got)
	}
	if got.State != "auto" || len(got.Songs) != 2 || got.Songs[0] != "a" || got.Songs[1] != "b" {
		t.Fatalf("应提取 state/songs：%#v", got)
	}
	if len(got.SongsMeta) != 1 || got.SongsMeta[0].ID != "s1" || got.SongsMeta[0].Name != "a" || got.SongsMeta[0].Duration != 201.5 {
		t.Fatalf("应提取 songs_meta：%#v", got)
	}
}
