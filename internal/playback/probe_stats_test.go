package playback

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProbeStatsCountRequestsHitAndFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.bin")
	if err := os.WriteFile(path, []byte("not an audio file"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := NewProber(func() string { return "" })
	_ = p.Probe(path)
	first := p.Stats()
	if first.Requests != 1 || first.CacheMisses != 1 || first.CacheHits != 0 || first.Failure != 1 {
		t.Fatalf("首次探测计数异常：%+v", first)
	}
	_ = p.Probe(path)
	second := p.Stats()
	if second.Requests != 2 || second.CacheHits != 1 || second.CacheMisses != 1 || second.Failure != 1 {
		t.Fatalf("失败结果缓存命中计数异常：%+v", second)
	}
	if (&Prober{}).Stats() != (ProbeStats{}) {
		t.Fatal("零值 Prober 的 Stats 应返回零值")
	}
}
