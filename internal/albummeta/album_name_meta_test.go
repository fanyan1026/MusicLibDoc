package albummeta

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestBuildAlbumNameMetaKeepsProvidedSongs(t *testing.T) {
	body := core.Obj{
		"name": "晴天", "artist": "周杰伦", "source": "netease", "id": "42",
		"songs": []interface{}{core.Obj{"title": "晴天"}}, "tracks_total": 1,
	}
	got := BuildAlbumNameMeta(body)
	if core.Str(got["name"]) != "晴天" || core.Str(got["source"]) != "netease" || core.Str(got["id"]) != "42" {
		t.Fatalf("基本字段错误：%v", got)
	}
	if songs, _ := got["songs"].([]interface{}); len(songs) != 1 {
		t.Fatalf("songs 不应被覆盖：%v", got["songs"])
	}
	if got["manual"] != true || core.Str(got["state"]) != "auto" {
		t.Fatalf("手动匹配标记错误：%v", got)
	}
}

func TestBuildAlbumNameMetaDefaults(t *testing.T) {
	got := BuildAlbumNameMeta(core.Obj{"name": "专辑"})
	if core.Str(got["source"]) != "手动" {
		t.Fatalf("默认来源应为手动：%v", got["source"])
	}
	if core.NumOr(got["score"], 0) != 100 {
		t.Fatalf("默认 score 应为 100：%v", got["score"])
	}
}
