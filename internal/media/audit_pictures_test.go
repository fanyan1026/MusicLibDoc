package media

// 审计 11 / 13 的回归：回退路径带封面不得删掉封底等多图资产；MP3 尾部 ID3v1 要跟着更新。

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

func mp3WithID3v1(t *testing.T, dir string, audio []byte) string {
	t.Helper()
	path := filepath.Join(dir, "song.mp3")
	v1 := make([]byte, 128)
	copy(v1, "TAG")
	copy(v1[3:33], []byte("Old Title"))
	copy(v1[33:63], []byte("Old Artist"))
	copy(v1[63:93], []byte("Old Album"))
	copy(v1[93:97], []byte("1999"))
	data := append([]byte{}, audio...)
	data = append(data, v1...)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRewriteMP3UpdatesID3v1(t *testing.T) {
	dir := t.TempDir()
	audio := []byte{0xFF, 0xFB, 0x90, 0x00, 0x01, 0x02, 0x03, 0x04}
	path := mp3WithID3v1(t, dir, audio)

	if err := RewriteMP3(path, map[string]string{"title": "New Title", "artist": "New Artist"}, nil, false, nil); err != nil {
		t.Fatalf("写标签失败：%v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	idx := bytesIndex(data, []byte("TAG"))
	if idx < 0 {
		t.Fatalf("ID3v1 尾部标签丢失，文件 %d 字节", len(data))
	}
	tail := data[idx:]
	if len(tail) != 128 {
		t.Fatalf("ID3v1 标签长度异常：TAG 之后 %d 字节（应为 128）；文件 %d，TAG 位置 %d，尾巴 %q", len(tail), len(data), idx, data[idx+128:])
	}
	if got := string(tail[3 : 3+len("New Title")]); got != "New Title" {
		t.Fatalf("ID3v1 标题未更新：%q", got)
	}
	if got := string(tail[33 : 33+len("New Artist")]); got != "New Artist" {
		t.Fatalf("ID3v1 歌手未更新：%q", got)
	}
	// 音频正文必须原样保留在 ID3v2 之后、ID3v1 之前。
	if !bytes.Contains(data, audio) {
		t.Fatal("音频正文丢失")
	}
}

func TestRewriteMP3WithoutID3v1DoesNotAddOne(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "plain.mp3")
	audio := []byte{0xFF, 0xFB, 0x90, 0x00, 0x11, 0x22}
	if err := os.WriteFile(path, audio, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RewriteMP3(path, map[string]string{"title": "T"}, nil, false, nil); err != nil {
		t.Fatalf("写标签失败：%v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) >= 128 && string(data[len(data)-128:len(data)-125]) == "TAG" {
		t.Fatal("原本没有 ID3v1 的文件不应新造一个尾部标签")
	}
}

func flacBlockHeader(typ byte, body []byte, last bool) []byte {
	h := []byte{typ, 0, 0, 0}
	n := len(body)
	h[1], h[2], h[3] = byte(n>>16), byte(n>>8), byte(n)
	if last {
		h[0] |= 0x80
	}
	return append(h, body...)
}

func flacPicture(typeCode uint32) []byte {
	var b []byte
	b = binary.BigEndian.AppendUint32(b, typeCode)
	b = append(b, []byte("image/jpeg")...)
	b = append(b, 0)
	b = append(b, []byte("desc")...)
	b = append(b, 0)
	for _, v := range []uint32{400, 400, 24, 0} {
		b = binary.BigEndian.AppendUint32(b, v)
	}
	b = append(b, 0xFF, 0xD8, 0xFF, 0xE0, 0, 0x10)
	dataLen := 6
	b = binary.BigEndian.AppendUint32(b, uint32(dataLen))
	b = append(b, 0xFF, 0xD8, 0xFF, 0xE0, 0, 0x10)
	return b
}

func TestUpdateFlacTagsKeepsBackCover(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "x.flac")
	var f []byte
	f = append(f, []byte("fLaC")...)
	f = append(f, flacBlockHeader(0, make([]byte, 34), false)...)   // STREAMINFO
	f = append(f, flacBlockHeader(4, []byte{0, 0, 0, 0}, false)...) // VORBIS_COMMENT（空）
	f = append(f, flacBlockHeader(6, flacPicture(4), false)...)     // 封底，不应被删
	f = append(f, flacBlockHeader(6, flacPicture(3), true)...)      // 正面，应被替换
	f = append(f, 0xFF, 0xF8, 0, 0, 0, 0, 0, 0)
	if err := os.WriteFile(path, f, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := UpdateFlacTags(path, map[string]string{"title": "T"}, nil, false, testCoverJPEG(t)); err != nil {
		t.Fatalf("写 FLAC 标签失败：%v", err)
	}
	info, err := ReadFLAC(path)
	if err != nil {
		t.Fatalf("回读失败：%v", err)
	}
	if len(info.Cover) == 0 {
		t.Fatal("正面封面没有写进去")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := countFlacPictures(raw); n < 2 {
		t.Fatalf("封底等多图资产被删除，剩余 PICTURE 块 %d 个（应为 2）", n)
	}
}

func countFlacPictures(data []byte) int {
	if len(data) < 4 || string(data[:4]) != "fLaC" {
		return 0
	}
	pos := 4
	n := 0
	for pos+4 <= len(data) {
		typ := data[pos] & 0x7F
		length := int(data[pos+1])<<16 | int(data[pos+2])<<8 | int(data[pos+3])
		if typ == 6 {
			n++
		}
		last := data[pos]&0x80 != 0
		pos += 4 + length
		if last {
			break
		}
	}
	return n
}

func testCoverJPEG(t *testing.T) []byte {
	t.Helper()
	// 最小的 JPEG 结构（SOI + APP0 + 一小段数据），NormalizeCoverForEmbedding 会按原样保留。
	return []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0, 1, 1, 0, 0, 1, 0, 1, 0, 0, 0xFF, 0xD9}
}

func bytesIndex(b, sub []byte) int {
	for i := 0; i+len(sub) <= len(b); i++ {
		if string(b[i:i+len(sub)]) == string(sub) {
			return i
		}
	}
	return -1
}
