package match

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestAlbumMetaFor(t *testing.T) {
	if got := AlbumMetaFor(nil, "a"); len(got) != 0 {
		t.Fatalf("nil 专辑表应返回空 Obj：%#v", got)
	}
	if got := AlbumMetaFor(map[string]any{"a": map[string]any{}}, ""); len(got) != 0 {
		t.Fatal("空 albumID 应返回空 Obj")
	}
	meta := map[string]any{"a": map[string]any{"name": "Album"}}
	if got := AlbumMetaFor(meta, "a"); core.Str(got["name"]) != "Album" {
		t.Fatalf("应返回对应专辑：%#v", got)
	}
}

func TestMetaTrusted(t *testing.T) {
	cases := []struct {
		name string
		meta map[string]any
		want bool
	}{
		{"无曲目表", map[string]any{"state": "auto"}, false},
		{"自动匹配", map[string]any{"songs": []interface{}{"a"}, "state": "auto"}, true},
		{"自动版本", map[string]any{"songs": []interface{}{"a"}, "state": "auto_version"}, true},
		{"人工确认", map[string]any{"songs": []interface{}{"a"}, "manual": true}, true},
		{"普通状态", map[string]any{"songs": []interface{}{"a"}, "state": "bad"}, false},
	}
	for _, c := range cases {
		if got := metaTrusted(c.meta); got != c.want {
			t.Errorf("%s: metaTrusted=%v，应为 %v", c.name, got, c.want)
		}
	}
}

func TestSlotForTrackWithoutMeta(t *testing.T) {
	if got := SlotForTrack(map[string]any{"album_id": "a"}, nil); got != nil {
		t.Fatalf("无专辑表时槽位应为 nil：%#v", got)
	}
	if got := SlotForTrack(map[string]any{}, map[string]any{"a": map[string]any{}}); got != nil {
		t.Fatalf("无 album_id 时槽位应为 nil：%#v", got)
	}
	if got := SlotForTrack(map[string]any{"album_id": "a"}, map[string]any{"a": map[string]any{"songs": []interface{}{"x"}}}); got != nil {
		t.Fatalf("未 trusted 的专辑不应给槽位：%#v", got)
	}
}

func TestAlbumPerfectWithoutData(t *testing.T) {
	if AlbumPerfect(map[string]any{}, nil) {
		t.Fatal("空记录不应判为完美专辑")
	}
	if AlbumPerfect(map[string]any{"album_id": "a"}, map[string]any{"a": map[string]any{}}) {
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
