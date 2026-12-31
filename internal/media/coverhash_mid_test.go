package media

import (
	"bytes"
	"testing"
)

// 同目录、同长度、首尾相同但中段不同的两张封面不能复用同一个哈希。
func TestCoverHashReuseDistinguishesMiddleBytes(t *testing.T) {
	dir := t.TempDir()
	n := 64 * 1024
	a := bytes.Repeat([]byte{0x11}, n)
	b := append([]byte(nil), a...)
	// 只改中段一个字节，首尾样本完全一致。
	b[n/2] ^= 0xFF
	ha := CoverHashReuse(dir, a)
	hb := CoverHashReuse(dir, b)
	if ha != CoverHash(a) || hb != CoverHash(b) {
		t.Fatalf("哈希不正确：a=%q/%q b=%q/%q", ha, CoverHash(a), hb, CoverHash(b))
	}
	if ha == hb {
		t.Fatal("中段不同的同长度封面复用了同一个哈希")
	}
	// 同一内容命中复用路径仍应返回相同哈希。
	if again := CoverHashReuse(dir, a); again != ha {
		t.Fatalf("同内容复用应稳定：%q vs %q", again, ha)
	}
}
