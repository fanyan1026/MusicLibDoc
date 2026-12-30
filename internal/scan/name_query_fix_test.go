package scan

import (
	"github.com/fanyan1026/MusicLibDoc/internal/naming"
	"testing"
)

// 歌手名里的 ft 不能被当成 feat 缩写切掉：Taylor Swift -> Taylor Swi 是实测 bug。
func TestParseArtistFeatWordBoundary(t *testing.T) {
	cases := []struct{ raw, want string }{
		{"Taylor Swift", "Taylor Swift"},
		{"Swift", "Swift"},
		{"Taylor Swift feat. Ice Spice", "Taylor Swift"},
		{"周杰伦 ft. 蔡依林", "周杰伦"},
		{"Drake ft. Rihanna", "Drake"},
	}
	for _, c := range cases {
		if got := parseArtist(c.raw).Main; got != c.want {
			t.Errorf("parseArtist(%q).Main=%q，应为 %q", c.raw, got, c.want)
		}
	}
}

// 专辑名清理不能把配对的右括号吃掉：1989 (Taylor's Version) -> 1989 (Taylor's Version。
func TestCleanAlbumNameKeepsBalancedParen(t *testing.T) {
	cases := map[string]string{
		"1989 (Taylor's Version)": "1989 (Taylor's Version)",
		"Album (Deluxe)":          "Album",
		"Album (2004) [FLAC]":     "Album",
		"2004 - Album":            "Album",
	}
	for in, want := range cases {
		if got := naming.CleanAlbumName(in); got != want {
			t.Errorf("naming.CleanAlbumName(%q)=%q，应为 %q", in, got, want)
		}
	}
}
