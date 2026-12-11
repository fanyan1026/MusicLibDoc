package jobs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProgressDuration(t *testing.T) {
	out := []byte("progress=continue\nout_time_us=12000000\nout_time_us=20000000\nprogress=end\n")
	if got, ok := progressDuration(out); !ok || got != 20 {
		t.Fatalf("progressDuration=%v,%v，期望 20,true", got, ok)
	}
	// 老版本 ffmpeg 只给 out_time_ms，单位仍是微秒。
	if got, ok := progressDuration([]byte("out_time_ms=3500000\n")); !ok || got != 3.5 {
		t.Fatalf("out_time_ms=%v,%v，期望 3.5,true", got, ok)
	}
	if _, ok := progressDuration([]byte("progress=end\n")); ok {
		t.Fatal("没有 out_time 时不应返回时长")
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
