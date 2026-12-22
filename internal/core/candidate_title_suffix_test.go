package core

import (
	"testing"
)

func TestStripCandidateArtistSuffix(t *testing.T) {
	cases := []struct {
		title, candArtist, localArtist, want string
	}{
		// 尾部是歌手名：剥掉。
		{"Delicate - Taylor Swift", "Taylor Swift", "Taylor Swift", "Delicate"},
		{"Welcome To New York - Taylor Swift", "Taylor Swift", "Taylor Swift", "Welcome To New York"},
		{"海阔天空 – BEYOND", "BEYOND", "BEYOND", "海阔天空"},
		// 尾部不是歌手名：保留（标题本身带分隔符）。
		{"Rock - Roll", "Some Artist", "Some Artist", "Rock - Roll"},
		{"Song - Live", "Taylor Swift", "Taylor Swift", "Song - Live"},
		// 无分隔符：原样。
		{"Delicate", "Taylor Swift", "Taylor Swift", "Delicate"},
	}
	for _, c := range cases {
		if got := stripCandidateArtistSuffix(c.title, c.candArtist, c.localArtist); got != c.want {
			t.Errorf("stripCandidateArtistSuffix(%q,%q,%q)=%q，应为 %q",
				c.title, c.candArtist, c.localArtist, got, c.want)
		}
	}
}

// 标题填成歌手名时，同专辑其它歌（"歌曲 - 歌手"）不应拿到虚高标题分挤进推荐。
func TestScoreCandidateStripsArtistSuffix(t *testing.T) {
	track := map[string]any{"title": "Taylor Swift", "artist": "Taylor Swift", "name": "Taylor Swift.flac", "duration": 232.0}
	wrong := &Candidate{Source: "LRCLIB", Title: "Delicate - Taylor Swift", Artist: "Taylor Swift", Duration: 232}
	withSuffix := TitleSim(Str(track["title"]), wrong.Title)                                                                    // 未剥离：约 0.84
	withoutSuffix := TitleSim(Str(track["title"]), stripCandidateArtistSuffix(wrong.Title, wrong.Artist, Str(track["artist"]))) // 剥离后：约 0.46
	if withoutSuffix >= withSuffix-0.2 {
		t.Errorf("剥离歌手名后标题相似度未明显下降：%v -> %v", withSuffix, withoutSuffix)
	}
	score := ScoreCandidatePy(track, wrong)
	if score > 71 {
		t.Errorf("错位候选元数据分=%v，剥掉歌手名后应低于 71", score)
	}
}
