package albummeta

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestBuildAlbumNameMetaKeepsProvidedSongs(t *testing.T) {
	in := AlbumNameInput{
		Name: "晴天", Artist: "周杰伦", Source: "netease", PlatformID: "42",
		Songs: []any{map[string]any{"title": "晴天"}}, TracksTotal: 1,
	}
	got := BuildAlbumNameMeta(in)
	if got.Name != "晴天" || got.Source != "netease" || got.PlatformID != "42" {
		t.Fatalf("基本字段错误：%+v", got)
	}
	if songs, _ := got.Extra["songs"].([]interface{}); len(songs) != 1 {
		t.Fatalf("songs 不应被覆盖：%v", got.Extra["songs"])
	}
	if !got.Manual || core.Str(got.Extra["state"]) != "auto" {
		t.Fatalf("手动匹配标记错误：%+v", got)
	}
}

func TestBuildAlbumNameMetaDefaults(t *testing.T) {
	got := BuildAlbumNameMeta(AlbumNameInput{Name: "专辑"})
	if got.Source != "手动" {
		t.Fatalf("默认来源应为手动：%+v", got)
	}
	if core.NumOr(got.Extra["score"], 0) != 100 {
		t.Fatalf("默认 score 应为 100：%v", got.Extra["score"])
	}
}

func TestBuildAlbumNameMetaKeepsExplicitZeroScore(t *testing.T) {
	zero := 0.0
	got := BuildAlbumNameMeta(AlbumNameInput{Name: "专辑", Score: &zero})
	if core.NumOr(got.Extra["score"], -1) != 0 {
		t.Fatalf("显式 score=0 应保留，实际 %v", got.Extra["score"])
	}
}
