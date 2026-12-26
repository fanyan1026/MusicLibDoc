package media

// 损坏/恶意 FLAC 可以接成千上万个「零长度元数据块」，每块都分配一个结构；
// 不做上限时内存会随文件字节数线性膨胀（NAS 直接 OOM）。

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadFlacBlocksRejectsTooManyBlocks(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bomb.flac")
	var buf []byte
	buf = append(buf, []byte("fLaC")...)
	// 5000 个 length=0 的块，最后一块（第 5000 个）不置 last 位：真实文件里
	// 这种结构只能来自损坏，解析必须在分配第 4097 个结构前就拒绝。
	for i := 0; i < 5000; i++ {
		buf = append(buf, 0x00, 0x00, 0x00, 0x00)
	}
	if err := os.WriteFile(p, buf, 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, _, err := readFlacBlocks(f); err == nil {
		t.Fatal("零长度块洪水必须被拒绝，否则内存会跟着文件膨胀")
	}
}

func TestReadFlacBlocksRejectsOversizeTotal(t *testing.T) {
	p := filepath.Join(t.TempDir(), "big.flac")
	var buf []byte
	buf = append(buf, []byte("fLaC")...)
	// 5 个 16MB 的块（总 80MB > 64MB 上限）：文件不存在也要先报上限错误，
	// 不先分配正文。
	for i := 0; i < 5; i++ {
		last := byte(0x00)
		if i == 4 {
			last = 0x80
		}
		buf = append(buf, last|0x04, 0xFF, 0xFF, 0xFF)
	}
	if err := os.WriteFile(p, buf, 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, _, err := readFlacBlocks(f); err == nil {
		t.Fatal("超过总量上限的元数据必须被拒绝")
	}
}

func TestReadFlacBlocksAcceptsNormalFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "ok.flac")
	// STREAMINFO(34 字节) + 一块 padding(0 字节，last 位置位)
	buf := []byte("fLaC")
	buf = append(buf, 0x00, 0x00, 0x00, 34)
	buf = append(buf, make([]byte, 34)...)
	buf = append(buf, 0x81, 0x00, 0x00, 0x00)
	buf = append(buf, []byte("audio")...)
	if err := os.WriteFile(p, buf, 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	blocks, audioStart, err := readFlacBlocks(f)
	if err != nil {
		t.Fatalf("正常文件不该报错：%v", err)
	}
	if len(blocks) != 2 {
		t.Fatalf("应读到 2 个块，实际 %d", len(blocks))
	}
	if audioStart != 4+4+34+4 {
		t.Fatalf("音频起始偏移算错：%d", audioStart)
	}
}

func TestReadFLACRejectsZeroLengthBlockFlood(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bomb.flac")
	buf := []byte("fLaC")
	for i := 0; i < 5000; i++ {
		buf = append(buf, 0x00, 0x00, 0x00, 0x00)
	}
	if err := os.WriteFile(p, buf, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFLAC(p); err == nil {
		t.Fatal("ReadFLAC 必须拒绝超过块数上限的零长度块洪水")
	}
}

func TestReadFLACRejectsTruncatedMetadata(t *testing.T) {
	p := filepath.Join(t.TempDir(), "trunc.flac")
	// STREAMINFO 声明 34 字节正文，但文件在正文中间截断。
	buf := []byte("fLaC")
	buf = append(buf, 0x00, 0x00, 0x00, 34)
	buf = append(buf, make([]byte, 10)...)
	if err := os.WriteFile(p, buf, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFLAC(p); err == nil {
		t.Fatal("截断的元数据必须返回错误，不能静默当成正常结束")
	}
}
