package media

import (
	"bytes"
	"os"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func v22Frame(id string, payload []byte) []byte {
	out := []byte(id)
	n := len(payload)
	out = append(out, byte(n>>16), byte(n>>8), byte(n))
	return append(out, payload...)
}

func TestParseID3v22Frames(t *testing.T) {
	pic := []byte{0, 'J', 'P', 'G', 3}
	pic = append(pic, []byte("cover\x00")...)
	pic = append(pic, 0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10)
	ult := []byte{0, 'e', 'n', 'g', 'd', 0x00}
	ult = append(ult, []byte("line1\nline2")...)
	txx := []byte{0, 'L', 'Y', 'R', 'I', 'C', 'S', 0x00}
	txx = append(txx, []byte("inline lyrics")...)

	var body []byte
	body = append(body, v22Frame("TT2", append([]byte{0}, []byte("Title22")...))...)
	body = append(body, v22Frame("TP1", append([]byte{0}, []byte("Artist22")...))...)
	body = append(body, v22Frame("TP2", append([]byte{0}, []byte("AlbumArtist22")...))...)
	body = append(body, v22Frame("TAL", append([]byte{0}, []byte("Album22")...))...)
	body = append(body, v22Frame("PIC", pic)...)
	body = append(body, v22Frame("ULT", ult)...)
	body = append(body, v22Frame("TXX", txx)...)

	info := &AudioInfo{Mp3Text: map[string]string{}, Lyrics: []InlineLyric{}}
	ParseID3(body, 2, info)
	if info.Title != "Title22" || info.Artist != "Artist22" || info.Album != "Album22" || info.AlbumArtist != "AlbumArtist22" {
		t.Fatalf("v2.2 文本帧解析错误：%+v", info)
	}
	if !core.LooksLikeImage(info.Cover) {
		t.Fatalf("v2.2 PIC 封面未解析：%v", info.Cover)
	}
	if info.Mp3USLT != "line1\nline2" {
		t.Fatalf("v2.2 ULT 歌词解析错误：%q", info.Mp3USLT)
	}
	if info.Mp3Text["LYRICS"] != "inline lyrics" {
		t.Fatalf("v2.2 TXX 字段解析错误：%v", info.Mp3Text)
	}
}

func TestNormalizeCoverRejectsOversizedBeforeMIME(t *testing.T) {
	cover := bytes.Repeat([]byte{0xFF}, CoverEmbedMax+1)
	if _, _, err := NormalizeCoverForEmbedding(cover); err == nil {
		t.Fatal("超过 CoverEmbedMax 的封面应被拒绝")
	}
}

func TestDeunsyncID3(t *testing.T) {
	in := []byte{0x41, 0xFF, 0x00, 0x42, 0xFF, 0x00}
	out := deunsyncID3(in)
	want := string([]byte{0x41, 0xFF, 0x42, 0xFF})
	if string(out) != want {
		t.Fatalf("deunsync 结果=% X，应为 % X", out, []byte(want))
	}
}

func v23Frame(id string, flags byte, payload []byte) []byte {
	out := []byte(id)
	n := len(payload)
	out = append(out, byte(n>>24), byte(n>>16), byte(n>>8), byte(n))
	out = append(out, 0, flags)
	return append(out, payload...)
}

func TestParseID3SkipsCompressedFrames(t *testing.T) {
	var body []byte
	body = append(body, v23Frame("TIT2", 0x80, append([]byte{0}, []byte("bad")...))...)
	body = append(body, v23Frame("TALB", 0, append([]byte{0}, []byte("Good Album")...))...)
	info := &AudioInfo{Mp3Text: map[string]string{}}
	ParseID3(body, 3, info)
	if info.Title != "" {
		t.Fatalf("压缩帧不应被当文本解析：%q", info.Title)
	}
	if info.Album != "Good Album" {
		t.Fatalf("压缩帧后的正常帧未解析：%q", info.Album)
	}
}

func v24Frame(id string, flags byte, payload []byte) []byte {
	out := []byte(id)
	n := len(payload)
	out = append(out, byte((n>>21)&0x7F), byte((n>>14)&0x7F), byte((n>>7)&0x7F), byte(n&0x7F))
	out = append(out, 0, flags)
	return append(out, payload...)
}

func TestParseID3v24DataLengthAndFrameUnsync(t *testing.T) {
	// enc=3 + "A" + 0xFF 0x00（unsync 插入的 0）+ "B"；前面再加 4 字节数据长度。
	payload := append([]byte{3, 'A', 0xFF, 0x00, 'B'}, 0)
	body := append([]byte{0, 0, 0, 0}, payload...)
	body = v24Frame("TIT2", 0x03, body)
	info := &AudioInfo{Mp3Text: map[string]string{}}
	ParseID3(body, 4, info)
	if len(info.Title) < 2 || info.Title[0] != 'A' {
		t.Fatalf("v2.4 帧级 unsync/数据长度处理错误：%q", info.Title)
	}
}

func TestParseID3v23ExtendedHeader(t *testing.T) {
	// v2.3 扩展头长度字段不含自身：填 6 表示后面还有 6 字节扩展数据。
	body := []byte{0, 0, 0, 6, 0, 0, 0, 0, 0, 0}
	body = append(body, v23Frame("TALB", 0, append([]byte{0}, []byte("Ext Album")...))...)
	info := &AudioInfo{Mp3Text: map[string]string{}}
	ParseID3WithHeader(body, 3, 0x40, info)
	if info.Album != "Ext Album" {
		t.Fatalf("v2.3 扩展头后的帧未解析：%q", info.Album)
	}
}

func TestReadMP3FallsBackToID3v1(t *testing.T) {
	tag := make([]byte, 128)
	copy(tag[:3], "TAG")
	copy(tag[3:33], "V1 Title")
	copy(tag[33:63], "V1 Artist")
	copy(tag[63:93], "V1 Album")
	path := t.TempDir() + "/v1.mp3"
	if err := os.WriteFile(path, append([]byte{0xFF, 0xFB, 0x90, 0x00}, tag...), 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := ReadMP3(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Title != "V1 Title" || info.Artist != "V1 Artist" || info.Album != "V1 Album" {
		t.Fatalf("ID3v1 兜底失败：%+v", info)
	}
}

// 封面块里的 descLen 是外部数据。必须先校验再累加 pos：32 位平台上超大值
// 会让 int 溢出成负数、pos 回退，后续切片越界 panic。这里用 0xFFFFFFFF 覆盖
// 该边界，同时验证结构合法的封面仍能解析。
func TestParsePictureRejectsHugeDescLen(t *testing.T) {
	build := func(descLen uint32, withTail bool) []byte {
		var b []byte
		b = append(b, 0, 0, 0, 3) // picture type = front cover
		mime := []byte("image/jpeg")
		var n [4]byte
		n[0], n[1], n[2], n[3] = 0, 0, 0, byte(len(mime))
		b = append(b, n[:]...)
		b = append(b, mime...)
		n[0], n[1], n[2], n[3] = byte(descLen>>24), byte(descLen>>16), byte(descLen>>8), byte(descLen)
		b = append(b, n[:]...)
		if withTail {
			b = append(b, make([]byte, 16)...) // width/height/depth/colors
			data := []byte{0xFF, 0xD8, 0xFF, 0xD9}
			n[0], n[1], n[2], n[3] = 0, 0, 0, byte(len(data))
			b = append(b, n[:]...)
			b = append(b, data...)
		}
		return b
	}

	if got := ParsePicture(build(0xFFFFFFFF, false)); got != nil {
		t.Fatalf("超大 descLen 必须拒绝，得到 %+v", got)
	}
	if got := ParsePicture(build(0x7FFFFFFF, false)); got != nil {
		t.Fatalf("越界 descLen 必须拒绝，得到 %+v", got)
	}

	pic := ParsePicture(build(0, true))
	if pic == nil {
		t.Fatal("结构合法的封面块应能解析")
	}
	if pic.Mime != "image/jpeg" || !bytes.Equal(pic.Data, []byte{0xFF, 0xD8, 0xFF, 0xD9}) {
		t.Fatalf("封面解析结果不对：mime=%q data=%v", pic.Mime, pic.Data)
	}
}
