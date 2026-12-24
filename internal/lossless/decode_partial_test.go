package lossless

import (
	"os"
	"strings"
	"testing"
)

// 让测试二进制充当「输出了部分 PCM 后非零退出」的假 ffmpeg。
func TestMain(m *testing.M) {
	if os.Getenv("MLD_LOSSLESS_FAKE_FFMPEG") == "1" {
		_, _ = os.Stdout.Write(make([]byte, 4096))
		os.Exit(2)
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
