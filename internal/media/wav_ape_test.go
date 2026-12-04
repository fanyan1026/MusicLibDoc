package media

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func minimalWAV() []byte {
	const (
		sampleRate = 44100
		channels   = 1
		bits       = 16
		dataSize   = 4
	)
	var b bytes.Buffer
	b.WriteString("RIFF")
	_ = binary.Write(&b, binary.LittleEndian, uint32(36+dataSize))
	b.WriteString("WAVE")
	b.WriteString("fmt ")
	_ = binary.Write(&b, binary.LittleEndian, uint32(16))
	_ = binary.Write(&b, binary.LittleEndian, uint16(1)) // PCM
	_ = binary.Write(&b, binary.LittleEndian, uint16(channels))
	_ = binary.Write(&b, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&b, binary.LittleEndian, uint32(sampleRate*channels*bits/8))
	_ = binary.Write(&b, binary.LittleEndian, uint16(channels*bits/8))
	_ = binary.Write(&b, binary.LittleEndian, uint16(bits))
	b.WriteString("data")
	_ = binary.Write(&b, binary.LittleEndian, uint32(dataSize))
	b.Write([]byte{0, 0, 0, 0})
	return b.Bytes()
}

func minimalAPE(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	b.WriteString("MAC ")
	_ = binary.Write(&b, binary.LittleEndian, uint16(3990))
	_ = binary.Write(&b, binary.LittleEndian, uint16(0))
	_ = binary.Write(&b, binary.LittleEndian, uint32(52))
	_ = binary.Write(&b, binary.LittleEndian, uint32(24))
	b.Write(make([]byte, 36))
	_ = binary.Write(&b, binary.LittleEndian, uint16(2000))
	_ = binary.Write(&b, binary.LittleEndian, uint16(0))
	_ = binary.Write(&b, binary.LittleEndian, uint32(73728))
	_ = binary.Write(&b, binary.LittleEndian, uint32(0))
	_ = binary.Write(&b, binary.LittleEndian, uint32(0))
	_ = binary.Write(&b, binary.LittleEndian, uint16(16))
	_ = binary.Write(&b, binary.LittleEndian, uint16(2))
	_ = binary.Write(&b, binary.LittleEndian, uint32(44100))
	return b.Bytes()
}

func TestWAVAPEReadAndWriteTags(t *testing.T) {
	cover, err := os.ReadFile(filepath.Join("testdata", "cover.jpg"))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		format string
		data   []byte
	}{
		{"song.wav", "wav", minimalWAV()},
		{"song.ape", "ape", minimalAPE(t)},
	}
	for _, tc := range cases {
		t.Run(tc.format, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), tc.name)
			if err := os.WriteFile(path, tc.data, 0o600); err != nil {
				t.Fatal(err)
			}
			before, err := ReadAudio(path)
			if err != nil {
				t.Fatalf("初始读取失败: %v", err)
			}
			if before.Format != tc.format {
				t.Fatalf("Format=%q，应为 %q", before.Format, tc.format)
			}
			if before.Bits == 0 || before.Rate == 0 || before.Channels == 0 {
				t.Fatalf("技术参数缺失: bits=%d rate=%d channels=%d", before.Bits, before.Rate, before.Channels)
			}

			lyrics := "[00:01.00]测试歌词\n[00:02.00]second line"
			err = WriteAudioTagsWithCover(path, map[string]string{
				"title":        "测试标题",
				"artist":       "测试艺人",
				"album":        "测试专辑",
				"album_artist": "专辑艺人",
				"year":         "2026",
				"track":        "7",
			}, cover, &lyrics, true)
			if err != nil {
				t.Fatalf("写入失败: %v", err)
			}
			after, err := ReadAudio(path)
			if err != nil {
				t.Fatalf("回读失败: %v", err)
			}
			if after.Title != "测试标题" || after.Artist != "测试艺人" ||
				after.Album != "测试专辑" || after.AlbumArtist != "专辑艺人" {
				t.Fatalf("字段未写回: %+v", after)
			}
			if after.Track != "7" {
				t.Fatalf("轨号未写回/读取: %q", after.Track)
			}
			if len(after.Lyrics) != 1 || !bytes.Contains([]byte(after.Lyrics[0].Text), []byte("测试歌词")) {
				t.Fatalf("歌词未写回: %+v", after.Lyrics)
			}
			if len(after.Cover) == 0 {
				t.Fatal("封面未写回")
			}
		})
	}
}
