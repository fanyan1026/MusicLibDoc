package storage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFingerprintFile(t *testing.T, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSampledFingerprintDetectsSampleWindows(t *testing.T) {
	buf := make([]byte, 5*FingerprintSampleBytes)
	for i := range buf {
		buf[i] = byte(i*7 + 3)
	}
	p := writeFingerprintFile(t, "large.flac", buf)
	base, err := SampledFingerprint(p)
	if err != nil || !strings.HasPrefix(base, SampledFingerprintPrefix) {
		t.Fatalf("采样指纹失败：%q %v", base, err)
	}
	if again, err := SampledFingerprint(p); err != nil || again != base {
		t.Fatalf("未改动时指纹应稳定：%q %v", again, err)
	}
	// 头/中/尾三个采样窗口内任一字节变化都必须改变指纹。
	positions := map[string]int64{"头": 0, "中": int64(len(buf) / 2), "尾": int64(len(buf) - 1)}
	for name, idx := range positions {
		orig := buf[idx]
		buf[idx] ^= 0xff
		if err := os.WriteFile(p, buf, 0o644); err != nil {
			t.Fatal(err)
		}
		if got, err := SampledFingerprint(p); err != nil || got == base {
			t.Fatalf("%s部窗口篡改后指纹应变化：%q %v", name, got, err)
		}
		buf[idx] = orig
	}
}

func TestSampledFingerprintKnownBoundaryBetweenWindows(t *testing.T) {
	buf := make([]byte, 5*FingerprintSampleBytes)
	for i := range buf {
		buf[i] = byte(i * 5)
	}
	p := writeFingerprintFile(t, "large.flac", buf)
	base, err := SampledFingerprint(p)
	if err != nil {
		t.Fatal(err)
	}
	// 已知边界：三段采样窗口之间的空洞（64KB–128KB 之间）不在指纹覆盖范围内，
	// 修改这里不能保证被发现；不要把它当成任意字节完整性校验。
	gap := FingerprintSampleBytes + FingerprintSampleBytes/4
	buf[gap] ^= 0xff
	if err := os.WriteFile(p, buf, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := SampledFingerprint(p)
	if err != nil {
		t.Fatal(err)
	}
	if got != base {
		t.Fatalf("采样窗口之间的空洞本不参与指纹，测试前提变化：%q vs %q", got, base)
	}
}

func TestSampledFingerprintSmallFileReadsAll(t *testing.T) {
	p := writeFingerprintFile(t, "small.flac", []byte("hello-world"))
	h1, err := SampledFingerprint(p)
	if err != nil || !strings.HasPrefix(h1, SampledFingerprintPrefix) {
		t.Fatalf("小文件指纹失败：%q %v", h1, err)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	raw[2] ^= 0xff
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if h2, err := SampledFingerprint(p); err != nil || h2 == h1 {
		t.Fatalf("小文件任意字节变化都应被采样指纹发现：%q %v", h2, err)
	}
	full1, err := SHA256File(p)
	if err != nil || len(full1) != 64 {
		t.Fatalf("完整 SHA-256 异常：%q %v", full1, err)
	}
}

func TestFingerprintMatchesLegacyFullAndSampled(t *testing.T) {
	p := writeFingerprintFile(t, "song.flac", []byte("content"))
	full, err := SHA256File(p)
	if err != nil {
		t.Fatal(err)
	}
	sampled, err := SampledFingerprint(p)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := FingerprintMatches(p, full); err != nil || !ok {
		t.Fatalf("旧版完整 SHA-256 应兼容匹配：%v %v", ok, err)
	}
	if ok, err := FingerprintMatches(p, sampled); err != nil || !ok {
		t.Fatalf("采样指纹应匹配：%v %v", ok, err)
	}
	if ok, err := FingerprintMatches(p, strings.Repeat("0", 64)); err != nil || ok {
		t.Fatalf("错误完整哈希应失配：%v %v", ok, err)
	}
	if ok, err := FingerprintMatches(p, SampledFingerprintPrefix+strings.Repeat("0", 64)); err != nil || ok {
		t.Fatalf("错误采样指纹应失配：%v %v", ok, err)
	}
	if ok, err := FingerprintMatches(p, ""); err != nil || ok {
		t.Fatalf("空期望指纹应视为无指纹：%v %v", ok, err)
	}
	if _, err := SampledFingerprint(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("不存在的文件应报错")
	}
	if _, err := SHA256File(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("不存在的文件应报错")
	}
	if _, err := FingerprintMatches(filepath.Join(t.TempDir(), "missing"), sampled); err == nil {
		t.Fatal("校验不存在文件应返回错误")
	}
}
