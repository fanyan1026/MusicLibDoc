package scan

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// 音轨号前缀剥离的实现和用例都在 core（core/trackname.go），这里只剩版本后缀。
func TestStripVersionSuffix(t *testing.T) {
	if got := stripVersionSuffix("晴天 (Live)"); got != "晴天" {
		t.Errorf("stripVersionSuffix=%q", got)
	}
	if got := stripVersionSuffix("晴天 [Remix]"); got != "晴天" {
		t.Errorf("stripVersionSuffix=%q", got)
	}
}

func TestLyricFingerprint(t *testing.T) {
	a := lyricFingerprint("[00:01.00]第一句\n[00:02.00]第二句\n[00:03.00]第三句")
	b := lyricFingerprint("[00:01.00]第一句\n[00:02.00]第二句\n[00:03.00]第三句")
	if a == "" || a != b {
		t.Fatalf("同一歌词指纹应稳定: %q vs %q", a, b)
	}
	if lyricFingerprint("[00:01.00]只有一句") != "" {
		t.Fatal("少于三句应返回空指纹")
	}
}

// 同一首歌在精选集/原专辑各一份，文件名格式不同（歌手前缀、音轨号位置），
// 不应被判为「歌词疑似错配」——这是 NAS 库里的主要误报来源。
func TestDuplicateLyricsIgnoresSameSongFormatDiff(t *testing.T) {
	dir := t.TempDir()
	lyric := "[00:01.00]第一句\n[00:02.00]第二句\n[00:03.00]第三句\n"
	lrcA, lrcB := filepath.Join(dir, "a.lrc"), filepath.Join(dir, "b.lrc")
	if err := os.WriteFile(lrcA, []byte(lyric), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lrcB, []byte(lyric), 0o644); err != nil {
		t.Fatal(err)
	}
	tracks := []model.Track{
		{ID: "1", Title: "绿洲", Name: "06. S.H.E - 绿洲.flac", LrcPath: lrcA},
		{ID: "2", Title: "绿洲", Name: "6 - 绿洲.flac", LrcPath: lrcB},
	}
	if hits := duplicateLyrics(tracks); len(hits) != 0 {
		t.Fatalf("同一首歌的格式差异不应报警，得到 %+v", hits)
	}

	// 旧库里 title 被写坏成歌手名时，靠文件名兜底也应判为同曲。
	tracks[0].Title = "S.H.E"
	tracks[1].Title = "S.H.E"
	if hits := duplicateLyrics(tracks); len(hits) != 0 {
		t.Fatalf("title 写坏时应靠文件名兜底，得到 %+v", hits)
	}
}

// 真正不同歌却共用同一份歌词，仍要报警保留手动核对入口。
func TestDuplicateLyricsKeepsRealMismatch(t *testing.T) {
	dir := t.TempDir()
	lyric := "[00:01.00]第一句\n[00:02.00]第二句\n[00:03.00]第三句\n"
	lrcA, lrcB := filepath.Join(dir, "a.lrc"), filepath.Join(dir, "b.lrc")
	if err := os.WriteFile(lrcA, []byte(lyric), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lrcB, []byte(lyric), 0o644); err != nil {
		t.Fatal(err)
	}
	tracks := []model.Track{
		{ID: "1", Title: "雨天", Name: "01 孫燕姿 - 雨天.flac", LrcPath: lrcA},
		{ID: "2", Title: "第一天", Name: "09 孫燕姿 - 第一天.flac", LrcPath: lrcB},
	}
	hits := duplicateLyrics(tracks)
	if len(hits) != 2 {
		t.Fatalf("真错配应双向报警，期望 2 得到 %d: %+v", len(hits), hits)
	}
}

func TestSameSongItem(t *testing.T) {
	cases := []struct {
		a, b model.Track
		want bool
	}{
		{model.Track{Title: "绿洲", Name: "06. S.H.E - 绿洲.flac"}, model.Track{Title: "绿洲", Name: "6 - 绿洲.flac"}, true},
		{model.Track{Title: "晴天 (Live)", Name: "01 - 晴天.flac"}, model.Track{Title: "晴天", Name: "晴天.flac"}, true},
		{model.Track{Title: "雨天", Name: "雨天.flac"}, model.Track{Title: "第一天", Name: "第一天.flac"}, false},
	}
	for _, c := range cases {
		a, b := c.a, c.b
		if got := sameSongItem(dupItemOf(&a), dupItemOf(&b)); got != c.want {
			t.Errorf("sameSongItem(dupItemOf) %v, %v=%v，应为 %v", a.Title, b.Title, got, c.want)
		}
	}
}
