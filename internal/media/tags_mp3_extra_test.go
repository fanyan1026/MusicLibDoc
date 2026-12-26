package media

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
)

var validMP3Frame = []byte{0xFF, 0xFB, 0x90, 0x64, 0x00, 0x00, 0x00, 0x00}

func writeMP3TestFile(t *testing.T, body []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "x.mp3")
	if err := os.WriteFile(p, body, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadMP3SkipsLeadingAPEv2LargerThanProbeWindow(t *testing.T) {
	const tagSize = 70000
	body := make([]byte, 32+tagSize+len(validMP3Frame)+64)
	copy(body[0:8], "APETAGEX")
	binary.LittleEndian.PutUint32(body[8:12], 2000)
	binary.LittleEndian.PutUint32(body[12:16], tagSize)
	// 头部其余字段保持 0；APEv2 标签占满 70 KiB，超过旧的 64 KiB 探测窗口。
	copy(body[32+tagSize:], validMP3Frame)
	p := writeMP3TestFile(t, body)
	info, err := ReadMP3(p)
	if err != nil {
		t.Fatalf("前置 APEv2 超过 64KiB 时不应误判非 MP3：%v", err)
	}
	if info.Format != "mp3" {
		t.Fatalf("格式应为 mp3：%+v", info)
	}
}

func TestReadMP3FreeFormatRecognizedConservatively(t *testing.T) {
	body := make([]byte, 1024)
	header := []byte{0xFF, 0xFB, 0x00, 0x00}
	for _, off := range []int{0, 100, 200} {
		copy(body[off:], header)
	}
	p := writeMP3TestFile(t, body)
	if _, err := ReadMP3(p); err != nil {
		t.Fatalf("连续自由码率帧头应被保守识别为 MP3：%v", err)
	}
	// 只有一个孤立自由码率帧头时不能误判（避免随机字节造成假阳性）。
	single := make([]byte, 1024)
	copy(single[10:], header)
	if _, err := ReadMP3(writeMP3TestFile(t, single)); err == nil {
		t.Fatal("孤立自由码率帧头不应通过 MP3 校验")
	}
}
