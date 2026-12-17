package scan

import "testing"

// 命名格式「音轨号 - 歌名 - 歌手」时，最后一段是歌手，不能当歌名。
func TestTitleFromStemDropsArtistTail(t *testing.T) {
	cases := []struct {
		stem, tagArtist, dirArtist, want string
	}{
		{"01 - Welcome To New York (Taylor's Version) - Taylor Swift", "Taylor Swift", "", "Welcome To New York (Taylor's Version)"},
		{"02 - Blank Space (Taylor's Version) - Taylor Swift", "", "Taylor Swift", "Blank Space (Taylor's Version)"},
		{"01 - 追不追及 - S.H.E", "S.H.E", "", "追不追及"},
		// 最后一段不是歌手时不能误删。
		{"01 - 晴天 (Live)", "周杰伦", "周杰伦", "晴天 (Live)"},
		{"01 - 海阔天空", "BEYOND", "", "海阔天空"},
		// 客串歌手写全也应识别。
		{"03 - 歌名 - S.H.E feat. 某人", "S.H.E feat. 某人", "", "歌名"},
	}
	for _, c := range cases {
		if got := titleFromStem(c.stem, c.tagArtist, c.dirArtist); got != c.want {
			t.Errorf("titleFromStem(%q,%q,%q)=%q，应为 %q", c.stem, c.tagArtist, c.dirArtist, got, c.want)
		}
	}
}
