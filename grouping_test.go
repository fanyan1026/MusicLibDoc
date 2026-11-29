package main

import "testing"

func TestArtistNormKeyMergesTraditionalAndSimplified(t *testing.T) {
	if got, want := artistNormKey("張學友"), artistNormKey("张学友"); got != want {
		t.Fatalf("繁简歌手名未归一：%q != %q", got, want)
	}
	if got, want := artistNormKey("周杰倫"), artistNormKey("周杰伦"); got != want {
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
		if got, want := artistNormKey(c[0]), artistNormKey(c[1]); got != want {
			t.Fatalf("%q 与 %q 未归一：%q != %q", c[0], c[1], got, want)
		}
	}
}

func TestAlbumArtistTagWinsOverTrackArtistVote(t *testing.T) {
	tracks := []Obj{
		{"artist_main": "甲", "album_artist_tag": "正确歌手"},
		{"artist_main": "甲", "album_artist_tag": ""},
		{"artist_main": "甲", "album_artist_tag": ""},
	}
	a := albumArtistOf(tracks, nil)
	if a.Main != "正确歌手" {
		t.Fatalf("有专辑艺术家标签时应优先使用标签，实际为 %q", a.Main)
	}
}

func TestAlbumArtistAliasMergesEnglishAndChinese(t *testing.T) {
	aliases := map[string]string{
		artistNormKey("Zhou Shen"): "周深",
		artistNormKey("周深"):        "周深",
	}
	tracks := []Obj{{"artist_main": "Zhou Shen"}, {"artist_main": "周深"}}
	a := albumArtistOf(tracks, aliases)
	if a.Main != "周深" {
		t.Fatalf("别名应合并到主名，实际为 %q", a.Main)
	}
	if a.Key != artistNormKey("周深") {
		t.Fatalf("合并后的 key 不一致：%q", a.Key)
	}
}

func TestNoAlbumArtistTagFallsBackToTrackArtist(t *testing.T) {
	tracks := []Obj{{"artist_main": "甲"}, {"artist_main": "甲"}}
	a := albumArtistOf(tracks, nil)
	if a.Main != "甲" {
		t.Fatalf("无专辑艺术家标签时应回退到曲目演唱者，实际为 %q", a.Main)
	}
}
