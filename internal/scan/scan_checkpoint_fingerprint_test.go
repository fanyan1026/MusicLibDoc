package scan

// 断点指纹的稳定性守卫：相同配置与扫描范围必须得到相同指纹，
// 真实配置或模式变化必须改变指纹。

import (
	"testing"
)

func TestScanCheckpointFingerprintStableForSameConfig(t *testing.T) {
	a := newScanCheckpoint(Config{Workers: 4, Pace: "balanced", SkipHidden: true}, true, []string{"/music"})
	b := newScanCheckpoint(Config{Workers: 4, Pace: "balanced", SkipHidden: true}, true, []string{"/music"})
	if a.disabled || b.disabled {
		t.Fatal("断点不应被禁用")
	}
	if a.fingerprint != b.fingerprint {
		t.Fatalf("相同配置应得到相同指纹：%s != %s", a.fingerprint, b.fingerprint)
	}
}

func TestScanCheckpointFingerprintTracksRealConfig(t *testing.T) {
	a := newScanCheckpoint(Config{Workers: 4, Pace: "balanced", SkipHidden: true}, true, []string{"/music"})
	cases := []struct {
		name string
		cp   *scanCheckpoint
	}{
		{"配置变化", newScanCheckpoint(Config{Workers: 8, Pace: "balanced", SkipHidden: true}, true, []string{"/music"})},
		{"写法变化", newScanCheckpoint(Config{Workers: 4, Pace: "gentle", SkipHidden: true}, true, []string{"/music"})},
		{"模式变化", newScanCheckpoint(Config{Workers: 4, Pace: "balanced", SkipHidden: true}, false, []string{"/music"})},
		{"根目录变化", newScanCheckpoint(Config{Workers: 4, Pace: "balanced", SkipHidden: true}, true, []string{"/music2"})},
	}
	for _, c := range cases {
		if c.cp.fingerprint == a.fingerprint {
			t.Errorf("%s 必须改变指纹", c.name)
		}
	}
}
