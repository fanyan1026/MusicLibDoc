package media

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// mp3FrameHeader 构造 MPEG1 Layer III / 128 kbps / 44.1 kHz / 立体声帧头。
func mp3FrameHeader() []byte { return []byte{0xFF, 0xFB, 0x90, 0x64} }

// 回归：旧实现只读前 8 KiB 音频就按这段长度算时长，128 kbps 得 0.5 秒，
// 歌词清理随后会把 duration+5 秒之后的所有行删掉。时长必须按整首音频字节算。
func TestReadMP3DurationUsesWholeFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "cbr.mp3")
	const seconds = 60
	size := 4 + int64(seconds)*128000/8
	buf := make([]byte, size)
	copy(buf, mp3FrameHeader())
	if err := os.WriteFile(path, buf, 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := ReadMP3(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Duration < seconds-1 || info.Duration > seconds+1 {
		t.Fatalf("128kbps 60 秒的文件时长应约 60 秒，实际 %.3f", info.Duration)
	}
	if info.DurationDeclared {
		t.Fatal("没有 Xing 帧数时，按文件大小算出的时长不能被当成头声明值")
	}
}

// VBR 文件的首帧码率不能代表全曲，优先用 Xing 头里的帧数。
func TestReadMP3DurationUsesXingFrames(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "vbr.mp3")
	buf := make([]byte, 200000)
	copy(buf, mp3FrameHeader())
	// 帧头之后是 32 字节 side info，然后是 Xing 头。
	const xing = 4 + 32
	copy(buf[xing:], []byte("Xing"))
	binary.BigEndian.PutUint32(buf[xing+4:], 1)    // flags: 有帧数字段
	binary.BigEndian.PutUint32(buf[xing+8:], 1000) // 1000 帧
	if err := os.WriteFile(path, buf, 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := ReadMP3(path)
	if err != nil {
		t.Fatal(err)
	}
	want := float64(1000) * 1152 / 44100
	if diff := info.Duration - want; diff > 0.05 || diff < -0.05 {
		t.Fatalf("应按 Xing 帧数得到 %.2f 秒，实际 %.2f", want, info.Duration)
	}
	if !info.DurationDeclared {
		t.Fatal("Xing 帧数算出的时长应标记为头声明值")
	}
	if time.Duration(info.Duration*float64(time.Second)) < 25*time.Second {
		t.Fatalf("VBR 时长明显偏小：%.2f", info.Duration)
	}
}
