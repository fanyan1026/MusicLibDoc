package intake

import (
	"errors"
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
	cleared := Entry{Hash: "old-hash", DstSize: 300, DstMTime: 400, DstHash: ""}
	if got := cleared.DestinationHash(); got != "" {
		t.Fatalf("TouchDstFile 指纹失败清空 DstHash 后不应回落旧 Hash：%q", got)
	}
	if sz, mt, h := cleared.DestinationFingerprint(); sz != 300 || mt != 400 || h != "" {
		t.Fatalf("应退回只比较大小的校验口径：%d/%d/%q", sz, mt, h)
	}
	if empty := (Entry{}).DestinationHash(); empty != "" {
		t.Fatalf("无哈希记录应返回空串：%q", empty)
	}
}

func TestTouchDstFileHashFailureStillRefreshesStampAndClearsHash(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "music", "song.flac")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("tagged-content"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := led.Add(Entry{
		Source: SourceInbox, Src: filepath.Join(dir, "inbox", "song.flac"), Dst: dst,
		Size: 10, MTime: 20, DstSize: 10, DstMTime: 20, Hash: "legacy-full-hash", DstHash: "legacy-full-hash",
	}); err != nil {
		t.Fatal(err)
	}
	oldSample := sampleFingerprintForTest
	t.Cleanup(func() { sampleFingerprintForTest = oldSample })
	sampleFingerprintForTest = func(string) (string, error) { return "", errors.New("read fingerprint failed") }
	hit, herr := led.TouchDstFile(dst)
	if !hit || herr == nil {
		t.Fatalf("指纹读取失败时应命中记录并返回错误：hit=%v err=%v", hit, herr)
	}
	e, ok := led.FindByDst(dst)
	if !ok {
		t.Fatal("记录丢失")
	}
	st, _ := os.Stat(dst)
	if e.DstSize != st.Size() || e.DstMTime != st.ModTime().UnixNano() {
		t.Fatalf("指纹失败仍应刷新大小/mtime：%d/%d", e.DstSize, e.DstMTime)
	}
	if e.DstHash != "" || e.DestinationHash() != "" {
		t.Fatalf("指纹失败应清空 DstHash 并退回只比较大小的校验口径：%q %q", e.DstHash, e.DestinationHash())
	}

	// 指纹恢复后重新刷新应写入 s1: 采样指纹，不再使用旧版全量哈希。
	sampleFingerprintForTest = oldSample
	hit, herr = led.TouchDstFile(dst)
	if !hit || herr != nil {
		t.Fatalf("恢复后刷新失败：hit=%v err=%v", hit, herr)
	}
	e2, _ := led.FindByDst(dst)
	if !strings.HasPrefix(e2.DstHash, "s1:") || e2.DestinationHash() != e2.DstHash {
		t.Fatalf("刷新后应写入采样指纹：%q", e2.DstHash)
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
