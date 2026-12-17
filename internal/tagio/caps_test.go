package tagio

import (
	"reflect"
	"testing"
)

// 扫描准入当前是 12 类。能力表放开新格式时，这个测试必须显式改，
// 避免 store 的 audioExt 悄悄多收/少收文件。
func TestScanExtensionsMatchCurrentProduct(t *testing.T) {
	want := map[string]bool{
		".flac": true, ".mp3": true, ".m4a": true, ".ogg": true,
		".opus": true, ".oga": true, ".wav": true, ".ape": true,
		".wma": true, ".asf": true, ".dsf": true, ".dff": true,
	}
	if got := ScanExtensions(); !reflect.DeepEqual(got, want) {
		t.Fatalf("扫描准入与当前产品不一致：got=%v want=%v", got, want)
	}
}

func TestCapsForReadWriteMatrix(t *testing.T) {
	cases := []struct {
		ext         string
		scan, read  bool
		write       bool
		writable    []Field
		cover, tags bool
	}{
		{".flac", true, true, true, textAndLyricsFields, true, true},
		{".mp3", true, true, true, textAndLyricsFields, true, true},
		{".m4a", true, true, true, textAndLyricsFields, true, true},
		{".m4b", false, true, true, textAndLyricsFields, true, true},
		{".mp4", false, true, true, textAndLyricsFields, true, true},
		{".wav", true, true, true, textAndLyricsFields, true, true},
		{".ape", true, true, true, textAndLyricsFields, true, true},
		{".dsf", true, true, true, textAndLyricsFields, true, true},
		{".dff", true, true, true, titleArtistFields, false, false},
		{".ogg", true, true, false, nil, false, false},
		{".opus", true, true, false, nil, false, false},
		{".oga", true, true, false, nil, false, false},
		{".wma", true, true, false, nil, false, false},
		{".asf", true, true, false, nil, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.ext, func(t *testing.T) {
			c := CapsFor(tc.ext)
			if c.Scan != tc.scan || c.Read != tc.read || c.Write != tc.write ||
				c.Cover != tc.cover || c.CustomTags != tc.tags {
				t.Fatalf("%s 能力不符：%+v", tc.ext, c)
			}
			if !reflect.DeepEqual(c.Writable, tc.writable) {
				t.Fatalf("%s 可写字段不符：got=%v want=%v", tc.ext, c.Writable, tc.writable)
			}
		})
	}
}

func TestDFFCapsRejectUnsupportedFields(t *testing.T) {
	c := CapsFor(".dff")
	if !c.CanWrite(FieldTitle) || !c.CanWrite(FieldArtist) {
		t.Fatal("DFF 应允许标题和歌手")
	}
	for _, field := range []Field{FieldAlbum, FieldAlbumArtist, FieldYear, FieldLyrics, FieldCover} {
		if c.CanWrite(field) {
			t.Fatalf("DFF 不应允许字段 %q", field)
		}
	}
	if c.Cover || c.CustomTags {
		t.Fatalf("DFF 不应允许封面或自定义字段：%+v", c)
	}
}

func TestCapsForNormalizesExtension(t *testing.T) {
	for _, ext := range []string{"FLAC", ".FLAC", "flac"} {
		if c := CapsFor(ext); c.Ext != ".flac" || !c.Read || !c.Write {
			t.Fatalf("扩展名 %q 未归一化：%+v", ext, c)
		}
	}
	if c := CapsFor(".unknown"); c.Read || c.Write || c.Scan {
		t.Fatalf("未知扩展名不应有读取/写入/扫描能力：%+v", c)
	}
}
