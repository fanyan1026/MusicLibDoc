package core

import (
	"encoding/hex"
	"testing"
)

func TestRandHex(t *testing.T) {
	if got := RandHex(0); got != "" {
		t.Fatalf("RandHex(0)=%q，应为空串", got)
	}
	if got := RandHex(-1); got != "" {
		t.Fatalf("RandHex(-1)=%q，应为空串", got)
	}
	got := RandHex(16)
	if len(got) != 32 {
		t.Fatalf("RandHex(16) 长度=%d，应为 32", len(got))
	}
	if _, err := hex.DecodeString(got); err != nil {
		t.Fatalf("RandHex 输出不是合法十六进制：%v", err)
	}
	if got == RandHex(16) {
		t.Fatal("两次 RandHex(16) 不应完全相同")
	}
}

func TestFillRandom(t *testing.T) {
	buf := make([]byte, 32)
	FillRandom(buf)
	allZero := true
	for _, b := range buf {
		if b != 0 {
			allZero = false
			break
		}
	}
	if allZero {
		t.Fatal("FillRandom 不应留下全零缓冲区")
	}
}
