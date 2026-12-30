package scan_test

import (
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

import (
	"testing"
)

func TestArtistNormKeyMergesTraditionalAndSimplified(t *testing.T) {
	if got, want := scan.ArtistNormKey("張學友"), scan.ArtistNormKey("张学友"); got != want {
		t.Fatalf("繁简歌手名未归一：%q != %q", got, want)
	}
	if got, want := scan.ArtistNormKey("周杰倫"), scan.ArtistNormKey("周杰伦"); got != want {
		t.Fatalf("繁简歌手名未归一：%q != %q", got, want)
	}
}

func TestArtistNormKeyMergesCommonBandSuffix(t *testing.T) {
	cases := [][2]string{
		{"黑豹", "黑豹乐队"},
		{"飞儿", "飞儿乐团"},
		{"S.H.E.", "S.H.E"},
		{"Beyond", "The Beyond Band"},
	}
	for _, c := range cases {
		if got, want := scan.ArtistNormKey(c[0]), scan.ArtistNormKey(c[1]); got != want {
			t.Fatalf("%q 与 %q 未归一：%q != %q", c[0], c[1], got, want)
		}
	}
}

func TestAlbumArtistTagWinsOverTrackArtistVote(t *testing.T) {
	tracks := []map[string]any{
		// 标签要占多数（≥60%）才采信：单首残留标签不能决定整张专辑。
		{"artist_main": "甲", "album_artist_tag": "正确歌手"},
		{"artist_main": "甲", "album_artist_tag": "正确歌手"},
		{"artist_main": "甲", "album_artist_tag": ""},
	}
	a := scan.AlbumArtistOf(codec.TracksFromObj(tracks), nil)
	if a.Main != "正确歌手" {
		t.Fatalf("有专辑艺术家标签时应优先使用标签，实际为 %q", a.Main)
	}
}

func TestAlbumArtistAliasMergesEnglishAndChinese(t *testing.T) {
	aliases := map[string]string{
		scan.ArtistNormKey("Zhou Shen"): "周深",
		scan.ArtistNormKey("周深"):        "周深",
	}
	tracks := []map[string]any{{"artist_main": "Zhou Shen"}, {"artist_main": "周深"}}
	a := scan.AlbumArtistOf(codec.TracksFromObj(tracks), aliases)
	if a.Main != "周深" {
		t.Fatalf("别名应合并到主名，实际为 %q", a.Main)
	}
	if a.Key != scan.ArtistNormKey("周深") {
		t.Fatalf("合并后的 key 不一致：%q", a.Key)
	}
}

func TestNoAlbumArtistTagFallsBackToTrackArtist(t *testing.T) {
	tracks := []map[string]any{{"artist_main": "甲"}, {"artist_main": "甲"}}
	a := scan.AlbumArtistOf(codec.TracksFromObj(tracks), nil)
	if a.Main != "甲" {
		t.Fatalf("无专辑艺术家标签时应回退到曲目演唱者，实际为 %q", a.Main)
	}
}
