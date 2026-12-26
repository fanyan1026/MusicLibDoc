package media_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/media"
)

func writeRawMP3(t *testing.T, body []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "x.mp3")
	if err := os.WriteFile(p, body, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// 正常 MP3（ID3v2 + 合法 MPEG 帧）应能读取标题。
func TestReadMP3AcceptsValidFrameAfterID3(t *testing.T) {
	tag := id3v23File(map[string][]byte{"TIT2": []byte{0, 'O', 'K'}})
	body := append(append([]byte{}, tag...), 0xFF, 0xFB, 0x90, 0x64, 0, 0)
	info, err := media.ReadMP3(writeRawMP3(t, body))
	if err != nil {
		t.Fatalf("合法 MP3 不应报错：%v", err)
	}
	if info.Title != "OK" {
		t.Fatalf("标题未解析：%q", info.Title)
	}
}

// 前置少量垃圾后出现合法帧头仍应识别，避免把带封套说明的文件误杀。
func TestReadMP3ToleratesLeadingGarbage(t *testing.T) {
	body := append([]byte("junk-before-audio"), 0xFF, 0xFB, 0x90, 0x64, 0, 0)
	if _, err := media.ReadMP3(writeRawMP3(t, body)); err != nil {
		t.Fatalf("前置垃圾后合法帧应可读：%v", err)
	}
}

// 错扩展名/空文件/只有 ID3 没有音频区都必须报容器错误，避免写入时破坏原文件。
func TestReadMP3RejectsWrongOrEmptyContainer(t *testing.T) {
	flac := append([]byte("fLaC"), 0x80, 0, 0, 34)
	flac = append(flac, make([]byte, 34)...)
	tagOnly := id3v23File(map[string][]byte{"TIT2": []byte{0, 'O', 'K'}})
	cases := []struct {
		name string
		data []byte
	}{
		{"flac renamed mp3", flac},
		{"empty", nil},
		{"id3 without audio", tagOnly},
		{"zeros after header", append(append([]byte{}, tagOnly...), bytes.Repeat([]byte{0}, 256)...)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := media.ReadMP3(writeRawMP3(t, tc.data)); err == nil {
				t.Fatal("非 MP3 容器应返回错误")
			}
		})
	}
}
