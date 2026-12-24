package core

import (
	"reflect"
	"testing"
)

// feat/ft 只有作为独立词或括号内子句时才切分，不能把 Feather / Feature / Defeat 切坏。
func TestSplitArtistsFeatWordBoundary(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"Feather", []string{"Feather"}},
		{"Feature", []string{"Feature"}},
		{"Defeat", []string{"Defeat"}},
		{"Taylor Swift", []string{"Taylor Swift"}},
		{"A feat. B", []string{"A", "B"}},
		{"A ft. B", []string{"A", "B"}},
		{"A feat B", []string{"A", "B"}},
		{"A feat.B", []string{"A", "B"}},
		{"A (feat. B)", []string{"A", "B"}},
		{"A（ft. B）", []string{"A", "B"}},
		{"A [feat. B]", []string{"A", "B"}},
		{"A (feat. B & C)", []string{"A", "B", "C"}},
		{"[Alexandros] feat. A", []string{"[Alexandros]", "A"}},
		{"Vicetone & William feat. 黄霄云", []string{"Vicetone", "William", "黄霄云"}},
		{"周杰伦、费玉清", []string{"周杰伦", "费玉清"}},
	}
	for _, c := range cases {
		if got := splitArtists(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("splitArtists(%q)=%v，期望 %v", c.in, got, c.want)
		}
	}
}

// 歌手名含 feat 子串时，文件名结尾的完整歌手名仍要被剥掉。
func TestTrackFullTitleKeepsFeatLikeArtist(t *testing.T) {
	track := map[string]any{"name": "晴天 - Feather.flac", "artist": "Feather", "title": "晴天"}
	if got := trackFullTitle(track); got != "晴天" {
		t.Fatalf("trackFullTitle 应剥掉歌手 Feather，实际 %q", got)
	}
}
