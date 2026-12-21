package playback

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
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
	_ = binary.Write(&b, binary.LittleEndian, uint16(1))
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

func TestProberCachesFallbackResult(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.wav")
	raw := minimalWAV()
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	mt := time.Unix(1700000000, 123000000)
	if err := os.Chtimes(path, mt, mt); err != nil {
		t.Fatal(err)
	}
	p := NewProber(nil)
	first := p.Probe(path)
	if len(first) == 0 {
		t.Fatal("内置解析应能读出 WAV 规格")
	}
	// 同大小、同 mtime 改坏内容：没有缓存会重新解析失败，命中缓存则返回第一次结果。
	if err := os.WriteFile(path, bytes.Repeat([]byte{0}, len(raw)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mt, mt); err != nil {
		t.Fatal(err)
	}
	if second := p.Probe(path); !reflect.DeepEqual(first, second) {
		t.Fatalf("解析结果必须缓存：first=%v second=%v", first, second)
	}
	p.ResetCache()
	if got := p.Probe(path); len(got) != 0 {
		t.Fatalf("清缓存后坏 WAV 不应再返回旧规格：%v", got)
	}
}

func TestNeedsTranscode(t *testing.T) {
	cases := []struct {
		name string
		info core.Obj
		want bool
	}{
		{"普通 flac", core.Obj{"codec": "flac", "sample_rate": 44100, "bits": 16, "channels": 2}, false},
		{"高采样率", core.Obj{"codec": "flac", "sample_rate": 384000}, true},
		{"24bit 以上", core.Obj{"codec": "flac", "bits": 32}, true},
		{"多声道", core.Obj{"codec": "flac", "channels": 6}, true},
		{"alac", core.Obj{"codec": "ALAC"}, true},
		{"ac3", core.Obj{"codec": "ac-3"}, true},
		{"dsd", core.Obj{"codec": "dsd64"}, true},
		{"dst", core.Obj{"codec": "dst"}, true},
		{"字符串数值", core.Obj{"sample_rate": "96000", "bits": "16"}, false},
		{"非法数值", core.Obj{"sample_rate": "x", "bits": "y"}, false},
	}
	for _, c := range cases {
		if got := NeedsTranscode(c.info); got != c.want {
			t.Errorf("%s: NeedsTranscode=%v，应为 %v", c.name, got, c.want)
		}
	}
}

func TestIntOfAndCtype(t *testing.T) {
	intCases := []struct {
		in   interface{}
		want int
		ok   bool
	}{
		{float64(3), 3, true},
		{int(7), 7, true},
		{"9", 9, true},
		{" 10 ", 10, true},
		{"x", 0, false},
		{nil, 0, false},
		{true, 0, false},
		{float32(2), 0, false},
		{int64(8), 0, false},
	}
	for _, c := range intCases {
		got, ok := IntOf(c.in)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("IntOf(%v)=(%d,%v)，应为 (%d,%v)", c.in, got, ok, c.want, c.ok)
		}
	}
	ctypes := map[string]string{
		"a.mp3": "audio/mpeg", "a.flac": "audio/flac", "a.m4a": "audio/mp4",
		"a.ogg": "audio/ogg", "a.wav": "audio/wav", "a.dsf": "audio/x-dsf",
		"a.unknown": "application/octet-stream",
	}
	for path, want := range ctypes {
		if got := Ctype(path); got != want {
			t.Errorf("Ctype(%q)=%q，应为 %q", path, got, want)
		}
	}
}

func makeFlacBlock(last bool, typ byte, body []byte) []byte {
	h := typ & 0x7F
	if last {
		h |= 0x80
	}
	n := len(body)
	return append([]byte{h, byte(n >> 16), byte(n >> 8), byte(n)}, body...)
}

func flacWithPicture(t *testing.T) (string, []byte) {
	t.Helper()
	streaminfo := makeFlacBlock(false, 0, bytes.Repeat([]byte{0}, 34))
	picture := makeFlacBlock(true, 6, bytes.Repeat([]byte{9}, 12))
	audio := bytes.Repeat([]byte{0x5A}, 2000)
	raw := append(append(append([]byte("fLaC"), streaminfo...), picture...), audio...)
	src := filepath.Join(t.TempDir(), "a.flac")
	if err := os.WriteFile(src, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return src, picture
}

func TestBadPictureAndStrip(t *testing.T) {
	src, picture := flacWithPicture(t)
	if !BadPictureUncached(src) {
		t.Fatal("畸形 PICTURE 应被识别")
	}
	dst := filepath.Join(t.TempDir(), "out.flac")
	if !StripPictures(src, dst, nil) {
		t.Fatal("合法 FLAC 应成功剥离封面块")
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(got, []byte("fLaC")) || bytes.Contains(got, picture[4:]) {
		t.Fatal("输出应保留 fLaC 头且剥掉 PICTURE")
	}
	if got[4]&0x80 == 0 {
		t.Fatalf("最后保留块应置 0x80：%#x", got[4])
	}
	bad := filepath.Join(t.TempDir(), "b.bin")
	if err := os.WriteFile(bad, []byte("NOTFLAC..."), 0o600); err != nil {
		t.Fatal(err)
	}
	if BadPictureUncached(bad) || StripPictures(bad, dst, nil) {
		t.Fatal("非 FLAC 文件应返回 false")
	}
}
