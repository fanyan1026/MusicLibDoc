package jobs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProgressDuration(t *testing.T) {
	out := []byte("progress=continue\nout_time=00:00:12.000000\nout_time_us=12000000\nout_time=00:00:20.000000\nout_time_us=20000000\nprogress=end\n")
	if got, ok := progressDuration(out); !ok || got != 20 {
		t.Fatalf("progressDuration=%v,%v，期望 20,true", got, ok)
	}
	// out_time 是主字段，和 out_time_us 不一致时以无单位的字符串为准。
	if got, ok := progressDuration([]byte("out_time=00:00:03.500000\nout_time_us=999999999\n")); !ok || got != 3.5 {
		t.Fatalf("out_time=%v,%v，期望 3.5,true", got, ok)
	}
	// 只有 out_time_us 时仍可回退。
	if got, ok := progressDuration([]byte("out_time_us=3500000\n")); !ok || got != 3.5 {
		t.Fatalf("out_time_us=%v,%v，期望 3.5,true", got, ok)
	}
	// out_time_ms 的单位在历史版本里有毫秒/微秒两种实现，不能安全换算，直接忽略。
	if _, ok := progressDuration([]byte("out_time_ms=3500000\n")); ok {
		t.Fatal("歧义的 out_time_ms 不应被采信")
	}
	if _, ok := progressDuration([]byte("progress=end\n")); ok {
		t.Fatal("没有 out_time 时不应返回时长")
	}
	if got, ok := parseFFmpegTime("100:02:03.250000"); !ok || got != 360123.25 {
		t.Fatalf("parseFFmpegTime(100h)=%v,%v", got, ok)
	}
	if _, ok := parseFFmpegTime("N/A"); ok {
		t.Fatal("N/A 不应解析成时长")
	}
}

func TestOggHasEOS(t *testing.T) {
	page := func(flag byte) []byte {
		b := make([]byte, 28)
		copy(b, "OggS")
		b[4] = 0 // version
		b[5] = flag
		b[26] = 1 // 一个 lacing 值
		b[27] = 0
		return b
	}
	dir := t.TempDir()
	good := filepath.Join(dir, "good.ogg")
	if err := os.WriteFile(good, page(0x04), 0o600); err != nil {
		t.Fatal(err)
	}
	if !oggHasEOS(good) {
		t.Fatal("带 EOS 位的结束页应判为完整")
	}
	bad := filepath.Join(dir, "bad.ogg")
	if err := os.WriteFile(bad, page(0x00), 0o600); err != nil {
		t.Fatal(err)
	}
	if oggHasEOS(bad) {
		t.Fatal("没有 EOS 位的页不应判为完整")
	}
}
