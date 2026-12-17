package lossless

import (
	"math"
	"testing"
)

func TestFFTRoundTrip(t *testing.T) {
	n := 1024
	re := make([]float64, n)
	im := make([]float64, n)
	for i := 0; i < n; i++ {
		re[i] = math.Sin(2*math.Pi*7*float64(i)/float64(n)) + 0.25
	}
	orig := append([]float64(nil), re...)
	fftRadix2(re, im)
	// 逆变换：共轭 → 正变换 → 共轭 → 除以 n。
	for i := range im {
		im[i] = -im[i]
	}
	fftRadix2(re, im)
	for i := range im {
		im[i] = -im[i]
	}
	for i := range re {
		re[i] /= float64(n)
		if math.Abs(re[i]-orig[i]) > 1e-9 {
			t.Fatalf("第 %d 点往返不一致：%.12f vs %.12f", i, re[i], orig[i])
		}
	}
}

func TestFFTSingleBinSine(t *testing.T) {
	// 整周期正弦的能量应集中在一个 bin 上，其余接近零。
	n := 1024
	frame := make([]float64, n)
	for i := 0; i < n; i++ {
		frame[i] = math.Sin(2 * math.Pi * 16 * float64(i) / float64(n))
	}
	db := spectrumDB(frame, hannWindow(n))
	peak := 0
	for k, v := range db {
		if v > db[peak] {
			peak = k
		}
	}
	if peak != 16 {
		t.Fatalf("峰值应在 bin 16，实际 %d", peak)
	}
	// 满幅正弦的峰值在 0dB 附近：归一化按窗系数和算，允许 1dB 的取整余量。
	if db[peak] < -6 || db[peak] > 1 {
		t.Fatalf("满幅正弦的峰值应在 0dB 附近，实际 %.1f", db[peak])
	}
	// 相邻 ±5 个 bin 之外应该低 40dB 以上。
	if db[peak+5] > db[peak]-40 {
		t.Fatalf("谱泄漏过大：bin%d=%.1f bin%d=%.1f", peak, db[peak], peak+5, db[peak+5])
	}
}
