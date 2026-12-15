package lossless

import (
	"math"
	"testing"
)

// shapedNoise 生成一段谱形可控的噪声：白噪声过一遍频域增益函数。
// 这样能精确造出「硬截止在某个频点」「内容只到 22.05k」「整体高频倾斜」，
// 而不必依赖任何外部音频文件。
func shapedNoise(n, rate int, seed uint64, gain func(freq float64) float64) []float64 {
	re := make([]float64, n)
	im := make([]float64, n)
	s := seed
	for i := 0; i < n; i++ {
		s = s*6364136223846793005 + 1442695040888963407
		re[i] = float64(int64(s>>11)%2000001)/1000000.0 - 1
	}
	fftRadix2(re, im)
	for k := 0; k <= n/2; k++ {
		g := gain(float64(k) * float64(rate) / float64(n))
		re[k] *= g
		im[k] *= g
		if k > 0 && k < n/2 {
			re[n-k] *= g
			im[n-k] *= g
		}
	}
	for i := range im {
		im[i] = -im[i]
	}
	fftRadix2(re, im)
	peak := 0.0
	for i := range re {
		re[i] /= float64(n)
		if a := math.Abs(re[i]); a > peak {
			peak = a
		}
	}
	if peak > 0 {
		for i := range re {
			re[i] = re[i] / peak * 0.5
		}
	}
	return re
}

func brickwall(cut float64) func(float64) float64 {
	return func(f float64) float64 {
		if f <= cut {
			return 1
		}
		return 0
	}
}

func TestFullBandReachingNyquistIsOK(t *testing.T) {
	// 内容顶到 44.1k 容器的天然上限：这是真无损的典型形态，
	// 不能因为顶部有个陡边就判成转码。
	sig := shapedNoise(8192, 44100, 7, brickwall(22000))
	v := Analyze(sig, 44100)
	if v.Level != LevelOK {
		t.Fatalf("满带宽噪声应判 ok，实际 %s（cutoff=%.0f cliff=%.1f hf=%.1f reasons=%v）",
			v.Level, v.CutoffHz, v.CliffDB, v.HFAttenuationDB, v.Reasons)
	}
}

func TestBrickwallAt18kIsFake(t *testing.T) {
	sig := shapedNoise(8192, 44100, 11, brickwall(18000))
	v := Analyze(sig, 44100)
	if v.Level != LevelFake {
		t.Fatalf("18kHz 硬截止应判 fake，实际 %s（cutoff=%.0f cliff=%.1f reasons=%v）",
			v.Level, v.CutoffHz, v.CliffDB, v.Reasons)
	}
	if v.CutoffHz < 17000 || v.CutoffHz > 19000 {
		t.Fatalf("截止点应在 18kHz 附近，实际 %.0f", v.CutoffHz)
	}
}

func TestUpsampleFrom44kIn48kIsUpsampled(t *testing.T) {
	// 48k 容器里内容止于 22.05k：44.1k 升上来的强证据。
	sig := shapedNoise(8192, 48000, 13, brickwall(22000))
	v := Analyze(sig, 48000)
	if v.Level != LevelUpsampled {
		t.Fatalf("48k 容器止于 22.05k 应判 upsampled，实际 %s（cutoff=%.0f cliff=%.1f reasons=%v）",
			v.Level, v.CutoffHz, v.CliffDB, v.Reasons)
	}
}

func TestNearStepButNotExactIsSuspect(t *testing.T) {
	// 22650Hz：离 22.05k 差 600Hz，既可能是重采样滤波器的尾巴，
	// 也可能是有损编码恰好切在这里，只能给线索。
	sig := shapedNoise(8192, 48000, 17, brickwall(22650))
	v := Analyze(sig, 48000)
	if v.Level != LevelSuspect {
		t.Fatalf("22.65k 截止应判 suspect，实际 %s（cutoff=%.0f reasons=%v）",
			v.Level, v.CutoffHz, v.Reasons)
	}
}

func TestGentleRolloffIsNotFake(t *testing.T) {
	// 15k 之后每 kHz 掉约 5.7dB 的自然倾斜：没有断崖，不能判有损。
	sig := shapedNoise(8192, 44100, 19, func(f float64) float64 {
		if f <= 15000 {
			return 1
		}
		return math.Pow(10, -((f-15000)/7000*40)/20)
	})
	v := Analyze(sig, 44100)
	if v.Level == LevelFake {
		t.Fatalf("平滑滚降不应判 fake（cutoff=%.0f cliff=%.1f hf=%.1f reasons=%v）",
			v.CutoffHz, v.CliffDB, v.HFAttenuationDB, v.Reasons)
	}
}

func TestSilenceIsUnknown(t *testing.T) {
	v := Analyze(make([]float64, 8192), 44100)
	if v.Level != LevelUnknown {
		t.Fatalf("静音应判 unknown，实际 %s", v.Level)
	}
}

func TestTooShortIsUnknown(t *testing.T) {
	v := Analyze(make([]float64, 100), 44100)
	if v.Level != LevelUnknown || len(v.Reasons) == 0 || v.Reasons[0] != ReasonTooShort {
		t.Fatalf("过短样本应判 unknown/too_short，实际 %s %v", v.Level, v.Reasons)
	}
}

func TestBadRateIsUnknown(t *testing.T) {
	sig := shapedNoise(8192, 44100, 23, brickwall(18000))
	v := Analyze(sig, 0)
	if v.Level != LevelUnknown || len(v.Reasons) == 0 || v.Reasons[0] != ReasonBadRate {
		t.Fatalf("采样率非法应判 unknown/bad_rate，实际 %s %v", v.Level, v.Reasons)
	}
}
