package intake

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEntryDestinationFingerprintPrefersTouchedHash(t *testing.T) {
	old := Entry{Size: 100, MTime: 200, Hash: "old-hash"}
	if got := old.DestinationHash(); got != "old-hash" {
		t.Fatalf("旧记录应回退到入库 Hash：%q", got)
	}
	if sz, mt, h := old.DestinationFingerprint(); sz != 100 || mt != 200 || h != "old-hash" {
		t.Fatalf("旧指纹异常：%d/%d/%q", sz, mt, h)
	}
	touched := old
	touched.DstSize, touched.DstMTime, touched.DstHash = 300, 400, "new-hash"
	if got := touched.DestinationHash(); got != "new-hash" {
		t.Fatalf("标签改写后的 DstHash 应优先：%q", got)
	}
	if sz, mt, h := touched.DestinationFingerprint(); sz != 300 || mt != 400 || h != "new-hash" {
		t.Fatalf("刷新后指纹异常：%d/%d/%q", sz, mt, h)
	}
	if empty := (Entry{}).DestinationHash(); empty != "" {
		t.Fatalf("无哈希记录应返回空串：%q", empty)
	}
}

func TestDestinationHashCoversLargeAndSmallFiles(t *testing.T) {
	dir := t.TempDir()
	small := filepath.Join(dir, "small.bin")
	large := filepath.Join(dir, "large.bin")
	if err := os.WriteFile(small, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(large, []byte(strings.Repeat("0123456789abcdef", 4096)), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{small, large} {
		h, err := HashFile(p)
		if err != nil {
			t.Fatalf("HashFile(%s): %v", p, err)
		}
		if len(h) != 64 || strings.ContainsAny(h, "ABCDEFGHIJKLMNOPQRSTUVWXYZ ") {
			t.Fatalf("哈希应为小写 64 位十六进制：%q", h)
		}
	}
}
