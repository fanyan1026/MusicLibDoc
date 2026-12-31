package lossless

import (
	"encoding/binary"
	"os"
	"strings"
	"testing"
	"time"
)

// 让测试二进制充当「输出了部分 PCM 后非零退出」或「首段静音、后段带尾零」的假 ffmpeg。
func TestMain(m *testing.M) {
	if os.Getenv("MLD_LOSSLESS_FAKE_FFMPEG") == "1" {
		_, _ = os.Stdout.Write(make([]byte, 4096))
		os.Exit(2)
	}
	if os.Getenv("MLD_LOSSLESS_FAKE_BITDEPTH") == "1" {
		start := ""
		for i := 0; i+1 < len(os.Args); i++ {
			if os.Args[i] == "-ss" {
				start = os.Args[i+1]
			}
		}
		const n = 4096
		buf := make([]byte, n*4)
		if start != "0.000" {
			for i := 0; i < n; i++ {
				v := int32(uint32(i*257+1) << 16)
				binary.LittleEndian.PutUint32(buf[i*4:], uint32(v))
			}
		}
		_, _ = os.Stdout.Write(buf)
		os.Exit(0)
	}
	if os.Getenv("MLD_LOSSLESS_FAKE_HANG") == "1" {
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestPartialDecodeWithNonZeroExitIsError(t *testing.T) {
	t.Setenv("MLD_LOSSLESS_FAKE_FFMPEG", "1")
	exe := os.Args[0]
	if _, err := decodeSegment(exe, "in.wav", 44100, 44100, 0, 1); err == nil {
		t.Fatal("非零退出（已有部分输出）不应被当成功解码")
	}
	if _, _, err := probeBitDepth(exe, "in.wav", 16, 0); err == nil {
		t.Fatal("位深探针在非零退出时不应返回结论")
	}
	if _, err := decodeWhole(exe, "in.wav", 22050, 1); err == nil {
		t.Fatal("整曲解码在非零退出时不应返回 PCM")
	} else if !strings.Contains(err.Error(), "解码失败") {
		t.Fatalf("错误应说明解码失败，实际 %v", err)
	}
}
