package scan

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestStripTrackPrefixAndVersion(t *testing.T) {
	cases := map[string]string{
		"01 - 晴天": "晴天",
		"01.晴天":   "晴天",
		"晴天":      "晴天",
	}
	for in, want := range cases {
		if got := stripTrackPrefix(in); got != want {
			t.Errorf("stripTrackPrefix(%q)=%q，应为 %q", in, got, want)
		}
	}
	if got := stripVersionSuffix("晴天 (Live)"); got != "晴天" {
		t.Errorf("stripVersionSuffix=%q", got)
	}
	if got := stripVersionSuffix("晴天 [Remix]"); got != "晴天" {
		t.Errorf("stripVersionSuffix=%q", got)
	}
}

func TestSongKeyNormalizes(t *testing.T) {
	a := songKey("01 - 晴天 (Live)")
	b := songKey("晴天")
	if a == "" || a != b {
		t.Fatalf("songKey 应把音轨号与版本后缀归一: %q vs %q", a, b)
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
	tracks := []Obj{
		{"id": "1", "title": "绿洲", "name": "06. S.H.E - 绿洲.flac", "lrc_path": lrcA},
		{"id": "2", "title": "绿洲", "name": "6 - 绿洲.flac", "lrc_path": lrcB},
	}
	if hits := DuplicateLyrics(tracks); len(hits) != 0 {
		t.Fatalf("同一首歌的格式差异不应报警，得到 %+v", hits)
	}

	// 旧库里 title 被写坏成歌手名时，靠文件名兜底也应判为同曲。
	tracks[0]["title"] = "S.H.E"
	tracks[1]["title"] = "S.H.E"
	if hits := DuplicateLyrics(tracks); len(hits) != 0 {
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
	tracks := []Obj{
		{"id": "1", "title": "雨天", "name": "01 孫燕姿 - 雨天.flac", "lrc_path": lrcA},
		{"id": "2", "title": "第一天", "name": "09 孫燕姿 - 第一天.flac", "lrc_path": lrcB},
	}
	hits := DuplicateLyrics(tracks)
	if len(hits) != 2 {
		t.Fatalf("真错配应双向报警，期望 2 得到 %d: %+v", len(hits), hits)
	}
}

func TestSameSongForDup(t *testing.T) {
	cases := []struct {
		a, b core.Obj
		want bool
	}{
		{core.Obj{"title": "绿洲", "name": "06. S.H.E - 绿洲.flac"}, core.Obj{"title": "绿洲", "name": "6 - 绿洲.flac"}, true},
		{core.Obj{"title": "晴天 (Live)", "name": "01 - 晴天.flac"}, core.Obj{"title": "晴天", "name": "晴天.flac"}, true},
		{core.Obj{"title": "雨天", "name": "雨天.flac"}, core.Obj{"title": "第一天", "name": "第一天.flac"}, false},
	}
	for _, c := range cases {
		if got := sameSongForDup(c.a, c.b); got != c.want {
			t.Errorf("sameSongForDup(%v, %v)=%v，应为 %v", c.a["title"], c.b["title"], got, c.want)
		}
	}
}
