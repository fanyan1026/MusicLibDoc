package lossless

import (
	"math"
	"testing"
)

// TestVerdictDecisionTable 用固定随机种子的合成频谱钉住判据层的关键判决。
// 全部只调用 Analyze（纯 PCM 样本 + 采样率），不依赖 ffmpeg 或外部音频文件。
func TestVerdictDecisionTable(t *testing.T) {
	const n = 8192
	cases := []struct {
		name         string
		rate         int
		seed         uint64
		gain         func(float64) float64
		wantLevel    string
		wantReason   string
		cutoffMin    float64
		cutoffMax    float64
		wantCutoffNo bool
	}{
		{
			name: "44.1k 硬截止 16k", rate: 44100, seed: 101,
			gain: brickwall(16000), wantLevel: LevelFake, wantReason: ReasonCliff,
			cutoffMin: 15500, cutoffMax: 16500,
		},
		{
			name: "44.1k 硬截止 19k", rate: 44100, seed: 102,
			gain: brickwall(19000), wantLevel: LevelFake, wantReason: ReasonCliff,
			cutoffMin: 18500, cutoffMax: 19500,
		},
		{
			name: "44.1k 低码率转码 20k 硬截止", rate: 44100, seed: 103,
			gain: brickwall(20000), wantLevel: LevelFake, wantReason: ReasonCliff,
			cutoffMin: 19500, cutoffMax: 20500,
		},
		{
			name: "48k 硬截止 20k", rate: 48000, seed: 104,
			gain: brickwall(20000), wantLevel: LevelFake, wantReason: ReasonCliff,
			cutoffMin: 19500, cutoffMax: 20500,
		},
		{
			name: "44.1k 满带宽天然边界", rate: 44100, seed: 105,
			gain: brickwall(22000), wantLevel: LevelOK,
			wantCutoffNo: true,
		},
		{
			name: "48k 容器 22.05k 升频台阶", rate: 48000, seed: 106,
			gain: brickwall(22000), wantLevel: LevelUpsampled, wantReason: ReasonStep44k,
			cutoffMin: 21000, cutoffMax: 23000,
		},
		{
			name: "44.1k 纯静音", rate: 44100,
			wantLevel: LevelUnknown, wantReason: ReasonNoSignal,
			wantCutoffNo: true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var sig []float64
			if c.gain == nil {
				sig = make([]float64, n)
			} else {
				sig = shapedNoise(n, c.rate, c.seed, c.gain)
			}
			v := Analyze(sig, c.rate)

			if v.Level != c.wantLevel {
				t.Fatalf("Level = %s，期望 %s（cutoff=%.0f cliff=%.1f hf=%.1f reasons=%v）",
					v.Level, c.wantLevel, v.CutoffHz, v.CliffDB, v.HFAttenuationDB, v.Reasons)
			}
			if c.wantReason != "" && !hasReasonCode(v.Reasons, c.wantReason) {
				t.Fatalf("Reasons = %v，缺少 %s", v.Reasons, c.wantReason)
			}
			if c.wantCutoffNo {
				if v.CutoffHz != -1 {
					t.Fatalf("不应检出截止点，CutoffHz = %.1f", v.CutoffHz)
				}
			} else if v.CutoffHz < c.cutoffMin || v.CutoffHz > c.cutoffMax {
				t.Fatalf("CutoffHz = %.0f，期望落在 [%.0f, %.0f]（cliff=%.1f reasons=%v）",
					v.CutoffHz, c.cutoffMin, c.cutoffMax, v.CliffDB, v.Reasons)
			}
			if v.NyquistHz != float64(c.rate)/2 {
				t.Fatalf("NyquistHz = %.1f，期望 %.1f", v.NyquistHz, float64(c.rate)/2)
			}
		})
	}
}

// TestBitDepthDecisionTable 用固定 PCM 整数样本覆盖位深注水判决：
// 16bit 左移 8 位塞进 24bit、20bit 塞进 24bit、真 24bit、原生 16bit 与静音。
func TestBitDepthDecisionTable(t *testing.T) {
	const n = 8192
	seedSample := func(seed uint64) uint64 {
		s := seed
		s = s*6364136223846793005 + 1442695040888963407
		return s
	}
	lcg := func(seed uint64, makeVal func(uint64) int32) []int32 {
		out := make([]int32, n)
		s := seed
		for i := range out {
			s = seedSample(s)
			out[i] = makeVal(s)
		}
		return out
	}

	cases := []struct {
		name       string
		bits       int
		samples    []int32
		wantEff    int
		wantPadded bool
	}{
		{
			name: "真 24bit 样本",
			bits: 24,
			samples: lcg(201, func(s uint64) int32 {
				return int32(int64(s>>16)%(1<<24)) - (1 << 23)
			}),
			wantEff: 24, wantPadded: false,
		},
		{
			name: "16bit 左移 8 位冒充 24bit",
			bits: 24,
			samples: lcg(202, func(s uint64) int32 {
				v := int32(int64(s>>20)%(1<<16)) - (1 << 15)
				return v << 8
			}),
			wantEff: 16, wantPadded: true,
		},
		{
			name: "20bit 左移 4 位冒充 24bit",
			bits: 24,
			samples: lcg(203, func(s uint64) int32 {
				v := int32(int64(s>>20)%(1<<20)) - (1 << 19)
				return v << 4
			}),
			wantEff: 20, wantPadded: true,
		},
		{
			name: "原生 16bit 不判注水",
			bits: 16,
			samples: lcg(204, func(s uint64) int32 {
				return int32(int64(s>>24)%(1<<16)) - (1 << 15)
			}),
			wantEff: 16, wantPadded: false,
		},
		{
			name:       "24bit 纯静音不判",
			bits:       24,
			samples:    make([]int32, n),
			wantEff:    24,
			wantPadded: false,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			eff, padded := CheckBitDepth(c.samples, c.bits)
			if eff != c.wantEff || padded != c.wantPadded {
				t.Fatalf("CheckBitDepth = (%d, %v)，期望 (%d, %v)", eff, padded, c.wantEff, c.wantPadded)
			}
		})
	}
}

// TestChannelsDecisionTable 钉住单/双声道差异：逐声道判定取最差，
// 数字静音声道跳过，两路都干净或都静音时回落到预期等级。
func TestChannelsDecisionTable(t *testing.T) {
	const (
		rate = 44100
		n    = 8192
	)
	clean := func(seed uint64) []float64 {
		return shapedNoise(n, rate, seed, brickwall(22000))
	}
	cut16k := func(seed uint64) []float64 {
		return shapedNoise(n, rate, seed, brickwall(16000))
	}
	silent := func() []float64 { return make([]float64, n) }

	cases := []struct {
		name        string
		channels    pcmChannels
		wantLevel   string
		wantChannel string
		cutoffMin   float64
		cutoffMax   float64
	}{
		{
			name:        "L 干净 R 有断崖",
			channels:    pcmChannels{clean(301), cut16k(302)},
			wantLevel:   LevelFake,
			wantChannel: "R",
			cutoffMin:   15500, cutoffMax: 16500,
		},
		{
			name:        "L 有断崖 R 干净",
			channels:    pcmChannels{cut16k(303), clean(304)},
			wantLevel:   LevelFake,
			wantChannel: "L",
			cutoffMin:   15500, cutoffMax: 16500,
		},
		{
			name:        "L 有断崖 R 数字静音",
			channels:    pcmChannels{cut16k(305), silent()},
			wantLevel:   LevelFake,
			wantChannel: "L",
			cutoffMin:   15500, cutoffMax: 16500,
		},
		{
			name:        "L 数字静音 R 干净",
			channels:    pcmChannels{silent(), clean(306)},
			wantLevel:   LevelOK,
			wantChannel: "R",
		},
		{
			name:        "双声道干净",
			channels:    pcmChannels{clean(307), clean(308)},
			wantLevel:   LevelOK,
			wantChannel: "L",
		},
		{
			name:        "双声道静音",
			channels:    pcmChannels{silent(), silent()},
			wantLevel:   LevelUnknown,
			wantChannel: "",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := analyzeChannels(c.channels, rate)
			if v.Level != c.wantLevel || v.Channel != c.wantChannel {
				t.Fatalf("analyzeChannels = %s/%q，期望 %s/%q（cutoff=%.0f reasons=%v）",
					v.Level, v.Channel, c.wantLevel, c.wantChannel, v.CutoffHz, v.Reasons)
			}
			if c.cutoffMin > 0 && (v.CutoffHz < c.cutoffMin || v.CutoffHz > c.cutoffMax) {
				t.Fatalf("CutoffHz = %.0f，期望落在 [%.0f, %.0f]（cliff=%.1f reasons=%v）",
					v.CutoffHz, c.cutoffMin, c.cutoffMax, v.CliffDB, v.Reasons)
			}
		})
	}
}

// 确保测试里合成浮点样本的幅度约束没有被意外放大或缩小：
// shapedNoise 的峰值应在 0.5 附近，避免静音阈值与 dB 断言失去意义。
func TestShapedNoisePeakStable(t *testing.T) {
	sig := shapedNoise(8192, 44100, 999, brickwall(18000))
	peak := 0.0
	for _, v := range sig {
		if a := math.Abs(v); a > peak {
			peak = a
		}
	}
	if math.Abs(peak-0.5) > 0.01 {
		t.Fatalf("shapedNoise 峰值 = %.4f，期望约 0.5", peak)
	}
}
