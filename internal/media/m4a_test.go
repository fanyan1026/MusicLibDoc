package media_test

import (
	"encoding/binary"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"os"
	"path/filepath"
	"testing"
)

func m4aBox(typ string, payload ...[]byte) []byte {
	var body []byte
	for _, p := range payload {
		body = append(body, p...)
	}
	out := make([]byte, 8)
	binary.BigEndian.PutUint32(out[0:4], uint32(8+len(body)))
	copy(out[4:8], typ)
	return append(out, body...)
}

func m4aTextItem(typ, value string) []byte {
	data := make([]byte, 8)
	binary.BigEndian.PutUint32(data[0:4], 1) // UTF-8
	return m4aBox(typ, m4aBox("data", append(data, []byte(value)...)))
}

func TestReadM4AAlbumArtistAndLyrics(t *testing.T) {
	mvhd := make([]byte, 4+16)
	binary.BigEndian.PutUint32(mvhd[12:16], 1000) // timescale
	binary.BigEndian.PutUint32(mvhd[16:20], 4200) // duration
	ilst := m4aBox("ilst",
		m4aTextItem("\xa9nam", "测试曲"),
		m4aTextItem("\xa9ART", "演唱者"),
		m4aTextItem("aART", "专辑艺术家"),
		m4aTextItem("\xa9alb", "测试专辑"),
		m4aTextItem("\xa9lyr", "[00:00.10]第一句"),
	)
	meta := m4aBox("meta", []byte{0, 0, 0, 0}, m4aBox("hdlr"), ilst)
	moov := m4aBox("moov", m4aBox("mvhd", mvhd), m4aBox("udta", meta))
	p := filepath.Join(t.TempDir(), "tag.m4a")
	if err := os.WriteFile(p, moov, 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := media.ReadAudio(p)
	if err != nil {
		t.Fatalf("读取 M4A 失败：%v", err)
	}
	if info.Format != "m4a" {
		t.Fatalf("media.ReadAudio 未分发给 M4A：%q", info.Format)
	}
	if info.AlbumArtist != "专辑艺术家" {
		t.Fatalf("aART 未读到，实际 %q", info.AlbumArtist)
	}
	if info.Title != "测试曲" || info.Artist != "演唱者" || info.Album != "测试专辑" {
		t.Fatalf("基础标签不正确：%+v", info)
	}
	if len(info.Lyrics) != 1 || info.Lyrics[0].Text != "[00:00.10]第一句" {
		t.Fatalf("内嵌歌词未读到：%+v", info.Lyrics)
	}
	if info.Duration < 4.19 || info.Duration > 4.21 {
		t.Fatalf("时长不正确：%v", info.Duration)
	}
}

// QuickTime 裸 meta（无 version/flags）经 ReadAudio 分发也必须读到标签。
func TestReadAudioM4ABareMeta(t *testing.T) {
	ilst := m4aBox("ilst",
		m4aTextItem("\xa9nam", "裸元曲"),
		m4aTextItem("\xa9ART", "裸元歌手"),
		m4aTextItem("\xa9lyr", "[00:00.10]第一句"),
	)
	meta := m4aBox("meta", m4aBox("hdlr", make([]byte, 8)), ilst) // 头后直接 hdlr
	moov := m4aBox("moov", m4aBox("udta", meta))
	p := filepath.Join(t.TempDir(), "bare.m4a")
	if err := os.WriteFile(p, moov, 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := media.ReadAudio(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.Title != "裸元曲" || info.Artist != "裸元歌手" {
		t.Fatalf("裸 meta 经 media.ReadAudio 未读到：%+v", info)
	}
	if len(info.Lyrics) != 1 || info.Lyrics[0].Text != "[00:00.10]第一句" {
		t.Fatalf("裸 meta 内嵌歌词未读到：%+v", info.Lyrics)
	}
}

func TestReadM4ATruncatedNoPanic(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bad.m4a")
	// 声明 64 位长度但后面没有内容，解析器应直接停止。
	if err := os.WriteFile(p, []byte{0, 0, 0, 1, 'm', 'o', 'o', 'v'}, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := media.ReadM4A(p); err == nil {
		t.Fatal("截断 MP4 缺少 moov 应报错，不能返回空标签")
	}
	// 只有 ftyp + 音频数据、没有 moov 的文件同样应与 FLAC/MP3 口径一致报错。
	p2 := filepath.Join(t.TempDir(), "nomoov.m4a")
	ftyp := []byte{0, 0, 0, 16, 'f', 't', 'y', 'p', 'M', '4', 'A', ' ', 0, 0, 0, 0}
	if err := os.WriteFile(p2, ftyp, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := media.ReadM4A(p2); err == nil {
		t.Fatal("缺少 moov 的 M4A 应报错")
	}
}
