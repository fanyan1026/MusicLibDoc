package cue

// CUE 解析的单元测试：纯文本，不需要音频、不需要 ffmpeg。

import (
	"os"
	"path/filepath"
	"testing"
)

const sample = `REM GENRE "Mandopop"
REM DATE "2003"
PERFORMER "蔡依林"
TITLE "看我72变"
FILE "蔡依林 - 看我72变.ape" WAVE
  TRACK 01 AUDIO
    TITLE "说爱你"
    PERFORMER "蔡依林"
    INDEX 01 00:00:00
  TRACK 02 AUDIO
    TITLE "看我72变"
    INDEX 00 03:41:50
    INDEX 01 03:45:00
  TRACK 03 AUDIO
    TITLE "假面的告白"
    PERFORMER "蔡依林"
    INDEX 01 07:30:25
`

func TestParseSheet(t *testing.T) {
	sh, err := Parse(sample)
	if err != nil {
		t.Fatal(err)
	}
	if sh.Album != "看我72变" || sh.Artist != "蔡依林" {
		t.Fatalf("专辑级标签不对：%+v", sh)
	}
	if sh.Genre != "Mandopop" || sh.Date != "2003" {
		t.Fatalf("REM 里的信息没取到：%q %q", sh.Genre, sh.Date)
	}
	if sh.File != "蔡依林 - 看我72变.ape" {
		t.Fatalf("FILE = %q", sh.File)
	}
	if len(sh.Tracks) != 3 {
		t.Fatalf("轨数 %d，想要 3", len(sh.Tracks))
	}
	// 第一轨起点 0，第二轨 3:45，第三轨 7:30:25 = 450 + 25/75
	if sh.Tracks[0].Start != 0 {
		t.Fatalf("第一轨起点 %v", sh.Tracks[0].Start)
	}
	if sh.Tracks[1].Start != 225 {
		t.Fatalf("第二轨起点 %v，想要 225", sh.Tracks[1].Start)
	}
	want3 := 450 + 25.0/75.0
	if d := sh.Tracks[2].Start - want3; d > 0.001 || d < -0.001 {
		t.Fatalf("第三轨起点 %v，想要 %v", sh.Tracks[2].Start, want3)
	}
	// 用 INDEX 01 而不是 INDEX 00：第二轨从 3:45 起，到第三轨 7:30:25 止。
	if d := sh.Tracks[1].Duration - (want3 - 225); d > 0.001 || d < -0.001 {
		t.Fatalf("第二轨时长 %v，想要 %v（按 INDEX 01 起算）", sh.Tracks[1].Duration, want3-225)
	}
	// 缺 PERFORMER 的轨用专辑级歌手补位（由调用方决定，解析层保持原样）
	if sh.Tracks[1].Artist != "" {
		t.Fatalf("第二轨没写 PERFORMER，不该凭空有值：%q", sh.Tracks[1].Artist)
	}
	// 最后一轨没有下一轨，End 留 0
	if sh.Tracks[2].End != 0 {
		t.Fatalf("最后一轨 End = %v，应当留 0", sh.Tracks[2].End)
	}
}

func TestParseQuotedSpaces(t *testing.T) {
	sh, err := Parse("TITLE \"A B  C\"\nFILE \"a b.flac\" WAVE\nTRACK 01 AUDIO\nTITLE \"x y\"\nINDEX 01 00:00:00\n")
	if err != nil {
		t.Fatal(err)
	}
	if sh.Album != "A B  C" {
		t.Fatalf("album = %q", sh.Album)
	}
	if sh.File != "a b.flac" {
		t.Fatalf("file = %q", sh.File)
	}
	if sh.Tracks[0].Title != "x y" {
		t.Fatalf("track title = %q", sh.Tracks[0].Title)
	}
}

func TestParseRejectsNoTrack(t *testing.T) {
	if _, err := Parse("PERFORMER \"x\"\nTITLE \"y\"\n"); err == nil {
		t.Fatal("没有 TRACK 应当报错")
	}
}

func TestParseFileGBK(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "x.cue")
	// GBK 编码的「说爱你」
	gbk := []byte{
		0xCB, 0xB5, 0xB0, 0xAE, 0xC4, 0xE3,
	}
	text := "TITLE \"" + string(gbk) + "\"\nTRACK 01 AUDIO\nTITLE \"" + string(gbk) + "\"\nINDEX 01 00:00:00\n"
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	sh, err := ParseFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if sh.Album != "说爱你" {
		t.Fatalf("GBK 没解对：%q", sh.Album)
	}
}

func TestOutputName(t *testing.T) {
	got := OutputName(Track{No: 3, Title: "A/B: C"})
	if got != "03 - A_B_ C.flac" {
		t.Fatalf("OutputName = %q", got)
	}
	if OutputName(Track{No: 7}) != "07.flac" {
		t.Fatalf("空标题应当只剩曲号")
	}
}
