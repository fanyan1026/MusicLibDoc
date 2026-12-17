package scan

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestAudioRenameTargetUsesMetadata(t *testing.T) {
	track := Obj{
		"path":       filepath.Join("music", "old.flac"),
		"tag_track":  "7/12",
		"tag_title":  "晴天",
		"tag_artist": "周杰伦",
		"title":      "文件名兜底",
		"track_no":   "99",
	}
	if got, want := AudioRenameTarget(track), "007 - 晴天 - 周杰伦.flac"; got != want {
		t.Fatalf("AudioRenameTarget=%q，应为 %q", got, want)
	}
	track["tag_title"] = ""
	if got := AudioRenameTarget(track); got != "" {
		t.Fatalf("标签标题为空时不应回落到文件名: %q", got)
	}
	track["tag_title"] = strings.Repeat("歌", 300)
	if got := AudioRenameTarget(track); len([]byte(got)) > 255 {
		t.Fatalf("目标文件名超过 255 字节: %d", len([]byte(got)))
	}
}

func TestAudioNameKeyAndSame(t *testing.T) {
	cases := map[string]string{
		"01 - Hello":      "hello",
		"Hello [Live]":    "hello",
		"07 - Hello (伴奏)": "hello",
	}
	for in, want := range cases {
		if got := AudioNameKey(in); got != want {
			t.Errorf("AudioNameKey(%q)=%q，应为 %q", in, got, want)
		}
	}
	if !SameAudioName("01 Hello", "Hello") {
		t.Fatal("带音轨号与不带音轨号应视为同名")
	}
	if SameAudioName("晴天", "夜曲") {
		t.Fatal("不同歌名不应匹配")
	}
}

func TestNormTrackNo(t *testing.T) {
	cases := map[string]string{
		"1":        "001",
		"01":       "001",
		"001":      "001",
		"12.":      "012",
		"1000":     "1000",
		"abc":      "",
		"":         "",
		"0":        "",
		"1/10":     "001",
		"Track 07": "007",
	}
	for in, want := range cases {
		if got := normTrackNo(in); got != want {
			t.Errorf("normTrackNo(%q)=%q，应为 %q", in, got, want)
		}
	}
}

func TestTrackID(t *testing.T) {
	a := TrackID("/music/a.flac")
	b := TrackID("/music/b.flac")
	if len(a) != 16 || len(b) != 16 {
		t.Fatalf("TrackID 长度=%d/%d", len(a), len(b))
	}
	if a == b {
		t.Fatal("不同路径应得到不同 ID")
	}
	if a != TrackID("/music/a.flac") {
		t.Fatal("同一路径 ID 应稳定")
	}
}

func TestSplitDisc(t *testing.T) {
	cases := []struct {
		in   string
		base string
		disc int
	}{
		{"Album CD1", "Album", 1},
		{"Album (Disc 2)", "Album", 2},
		{"Album", "Album", 0},
	}
	for _, c := range cases {
		base, disc := splitDisc(c.in)
		if base != c.base || disc != c.disc {
			t.Errorf("splitDisc(%q)=(%q,%d)，应为 (%q,%d)", c.in, base, disc, c.base, c.disc)
		}
	}
}

func TestParseArtistDir(t *testing.T) {
	p := filepath.Join("root", "周杰伦", "七里香", "01 七里香.flac")
	artist, album, disc, raw, discDir := ParseArtistDir(p)
	if artist != "周杰伦" || album != "七里香" || disc != 0 || raw != "七里香" || discDir != "" {
		t.Fatalf("解析结果=(%q,%q,%d,%q,%q)", artist, album, disc, raw, discDir)
	}

	p = filepath.Join("root", "周杰伦", "七里香", "CD1", "01.flac")
	artist, album, disc, _, discDir = ParseArtistDir(p)
	if artist != "周杰伦" || album != "七里香" || disc != 1 || discDir != "CD1" {
		t.Fatalf("disc 目录解析=(%q,%q,%d,%q)", artist, album, disc, discDir)
	}
}

func TestIsVariousArtist(t *testing.T) {
	for _, name := range []string{"群星", "Various Artists", "various artists"} {
		if !IsVariousArtist(name) {
			t.Errorf("%q 应识别为合辑歌手", name)
		}
	}
	for _, name := range []string{"周杰伦", "Taylor Swift", ""} {
		if IsVariousArtist(name) {
			t.Errorf("%q 不应识别为合辑歌手", name)
		}
	}
}

func TestCleanAlbumName(t *testing.T) {
	cases := map[string]string{
		"Album (2004) [FLAC]": "Album",
		"2004 - Album":        "Album",
		"Album 2004":          "Album",
		"Album (Deluxe)":      "Album",
	}
	for in, want := range cases {
		if got := CleanAlbumName(in); got != want {
			t.Errorf("CleanAlbumName(%q)=%q，应为 %q", in, got, want)
		}
	}
}

func TestAlbumDisplayNameTagFirst(t *testing.T) {
	cases := []struct {
		tag, dir, want string
	}{
		{"加州旅店", "2", "加州旅店"},
		{"", "2", "未分类专辑（2）"},
		{"", "", "未分类专辑"},
		{"  ", "  ", "未分类专辑"},
	}
	for _, c := range cases {
		if got := AlbumDisplayName(c.tag, c.dir); got != c.want {
			t.Errorf("AlbumDisplayName(%q,%q)=%q，应为 %q", c.tag, c.dir, got, c.want)
		}
	}
}

func TestNumeralToDigits(t *testing.T) {
	cases := map[string]string{
		"第十二章": "第12章",
		"二十":   "20",
		"十":    "10",
		"三":    "三",
	}
	for in, want := range cases {
		if got := NumeralToDigits(in); got != want {
			t.Errorf("NumeralToDigits(%q)=%q，应为 %q", in, got, want)
		}
	}
}

func TestAlbumKeyAndSameName(t *testing.T) {
	if !sameAlbumName("Album (Deluxe)", "Album") {
		t.Fatal("豪华版与普通版应视为同名专辑")
	}
	if sameAlbumName("晴天", "夜曲") {
		t.Fatal("不同专辑不应同名")
	}
	if got := albumKey("Album (Deluxe)"); got == "" {
		t.Fatal("albumKey 不应为空")
	}
}

func TestSimRatio(t *testing.T) {
	if got := simRatio("abc", "abc"); got != 1.0 {
		t.Fatalf("相同字符串相似度=%v", got)
	}
	if got := simRatio("abc", "xyz"); got != 0.0 {
		t.Fatalf("完全不同相似度=%v", got)
	}
	if got := simRatio("", "abc"); got != 0.0 {
		t.Fatalf("空串相似度=%v", got)
	}
	if got := simRatio("abcd", "abxd"); got < 0.7 || got > 0.8 {
		t.Fatalf("部分相同相似度=%v", got)
	}
}

func TestLooksLikeAlbumFolder(t *testing.T) {
	for _, name := range []string{"CD1", "Disc 2", "2004 - Album", "音乐", ""} {
		if !LooksLikeAlbumFolder(name) {
			t.Errorf("%q 应像容器/专辑目录", name)
		}
	}
	if LooksLikeAlbumFolder("七里香") {
		t.Fatal("普通专辑名不应被当成容器目录")
	}
}
