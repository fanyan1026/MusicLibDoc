package albummeta

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func TestAlbumQueryHint(t *testing.T) {
	first := codec.TrackFromObj(map[string]any{
		"tag_album":  "1989 (Taylor's Version)",
		"album":      "2023 - 1989 (Taylor's Version)",
		"album_name": "未分类专辑（1989 (Taylor's Version)）",
	})
	// 无手动输入：优先标签原值，不带未分类前缀。
	if got := albumQueryHint(first, ""); got != "1989 (Taylor's Version)" {
		t.Errorf("无手动输入 hint=%q，应为 1989 (Taylor's Version)", got)
	}
	// 手动框里残留兜底显示名：剥掉前缀。
	if got := albumQueryHint(first, "未分类专辑 (1989 (Taylor's Version))"); got != "1989 (Taylor's Version)" {
		t.Errorf("手动兜底名 hint=%q，应为 1989 (Taylor's Version)", got)
	}
	// 无标签时：从显示名剥掉兜底前缀。
	noTag := codec.TrackFromObj(map[string]any{"album_name": "未分类专辑（25）"})
	if got := albumQueryHint(noTag, ""); got != "25" {
		t.Errorf("无标签 hint=%q，应为 25", got)
	}
	// 用户显式输入普通名字：原样。
	if got := albumQueryHint(first, "1989"); got != "1989" {
		t.Errorf("手动普通名 hint=%q，应为 1989", got)
	}
}

func TestStripFallbackPrefix(t *testing.T) {
	cases := map[string]string{
		"未分类专辑（1989 (Taylor's Version)）": "1989 (Taylor's Version)",
		"未分类专辑 (25)":                     "25",
		"未分类专辑":                          "未分类专辑",
		"25 (Deluxe)":                    "25 (Deluxe)",
	}
	for in, want := range cases {
		if got := stripFallbackPrefix(in); got != want {
			t.Errorf("stripFallbackPrefix(%q)=%q，应为 %q", in, got, want)
		}
	}
}
