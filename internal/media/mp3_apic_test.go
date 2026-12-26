package media_test

import (
	"bytes"
	"encoding/binary"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"os"
	"path/filepath"
	"testing"
)

// id3APICFrame 造一个 APIC 帧（frame body，不含 10 字节帧头）。
// enc: 0=ISO-8859-1, 1=UTF-16 BOM, 3=UTF-8；desc 用对应编码的终止符。
func id3APICFrame(enc byte, mime, desc string, pic []byte) []byte {
	b := []byte{enc}
	b = append(b, []byte(mime)...)
	b = append(b, 0)          // mime 单字节终止
	b = append(b, 3)          // front cover
	if enc == 1 || enc == 2 { // UTF-16 描述：BOM + 字符 + 双 0 终止
		b = append(b, 0xFF, 0xFE)
		for _, r := range desc {
			b = append(b, byte(r), 0)
		}
		b = append(b, 0, 0)
	} else {
		b = append(b, []byte(desc)...)
		b = append(b, 0)
	}
	return append(b, pic...)
}

// id3v23File 把若干帧包成 ID3v2.3 文件（frame size 用普通 big-endian）。
func id3v23File(frames map[string][]byte) []byte {
	var body []byte
	for id, data := range frames {
		body = append(body, []byte(id)...)
		var sz [4]byte
		binary.BigEndian.PutUint32(sz[:], uint32(len(data)))
		body = append(body, sz[:]...)
		body = append(body, 0, 0)
		body = append(body, data...)
	}
	var tagSize [4]byte
	binary.BigEndian.PutUint32(tagSize[:], uint32(len(body)))
	// v2.3 的 tag size 是 syncsafe，但这里 body 很小，BE 与 syncsafe 一致。
	out := []byte("ID3\x03\x00\x00")
	out = append(out, tagSize[:]...)
	return append(out, body...)
}

var jpegBytes = []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01, 0xFF, 0xD9}
var pngBytes = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n', 0x00, 0x00, 0x00, 0x0D}

func writeMP3(t *testing.T, data []byte) string {
	t.Helper()
	// 末尾补一个合法 MPEG Layer III 帧头，ReadMP3 现在会校验容器而不是只认 ID3。
	data = append(append([]byte{}, data...), 0xFF, 0xFB, 0x90, 0x64)
	p := filepath.Join(t.TempDir(), "a.mp3")
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadMP3EmbeddedCover(t *testing.T) {
	// 单个 APIC，ISO-8859-1 描述，JPEG 封面。
	p := writeMP3(t, id3v23File(map[string][]byte{
		"APIC": id3APICFrame(0, "image/jpeg", "", jpegBytes),
	}))
	info, err := media.ReadMP3(p)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(info.Cover, jpegBytes) {
		t.Fatalf("封面未解析：got %x want %x", info.Cover, jpegBytes)
	}
}

func TestReadMP3EmbeddedCoverUTF16Desc(t *testing.T) {
	// UTF-16(BOM) 描述：验证按 2 字节步进找双 0 终止符，图片起点不错位。
	p := writeMP3(t, id3v23File(map[string][]byte{
		"APIC": id3APICFrame(1, "image/png", "front", pngBytes),
	}))
	info, err := media.ReadMP3(p)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(info.Cover, pngBytes) {
		t.Fatalf("UTF-16 描述封面解析错位：got %x want %x", info.Cover, pngBytes)
	}
}

func TestReadMP3CoverTakesLargest(t *testing.T) {
	// 多张 APIC 时取字节最大的（通常最高分辨率的 front cover）。
	small := append([]byte{0xFF, 0xD8, 0xFF}, make([]byte, 4)...)
	small = append(small, 0xFF, 0xD9)
	big := append([]byte{0xFF, 0xD8, 0xFF}, make([]byte, 40)...)
	big = append(big, 0xFF, 0xD9)
	// 手工拼两帧（map 无法保证顺序，这里显式构造）。
	var body []byte
	for _, pic := range [][]byte{small, big} {
		fr := id3APICFrame(0, "image/jpeg", "", pic)
		body = append(body, "APIC"...)
		var sz [4]byte
		binary.BigEndian.PutUint32(sz[:], uint32(len(fr)))
		body = append(body, sz[:]...)
		body = append(body, 0, 0)
		body = append(body, fr...)
	}
	var tagSize [4]byte
	binary.BigEndian.PutUint32(tagSize[:], uint32(len(body)))
	f := append([]byte("ID3\x03\x00\x00"), tagSize[:]...)
	f = append(f, body...)
	p := writeMP3(t, f)
	info, err := media.ReadMP3(p)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(info.Cover, big) {
		t.Fatalf("应取最大封面，got len=%d want len=%d", len(info.Cover), len(big))
	}
}

func TestReadMP3IgnoresNonImageAPIC(t *testing.T) {
	// APIC 里塞非图片数据（如 URL 引用）不应被当成封面。
	p := writeMP3(t, id3v23File(map[string][]byte{
		"APIC": id3APICFrame(0, "-->", "", []byte("http://example.com/cover.jpg")),
	}))
	info, err := media.ReadMP3(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(info.Cover) != 0 {
		t.Fatalf("非图片 APIC 不应被当封面：%x", info.Cover)
	}
}
