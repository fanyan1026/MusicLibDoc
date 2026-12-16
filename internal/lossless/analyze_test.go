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

func TestUpsampleWithResamplerTailIsUpsampled(t *testing.T) {
	// 真升频经过重采样滤波器后，22.05k 之上还留有 -90dB 级的滤波器尾巴，
	// 断崖会被抹平（真机样本只剩 9dB），只能靠台阶两侧的能量差来认。
	sig := shapedNoise(8192, 96000, 29, func(f float64) float64 {
		if f <= 22050 {
			return 1
		}
		return 0.00002
	})
	v := Analyze(sig, 96000)
	if v.Level != LevelUpsampled || !hasReason(v.Reasons, ReasonStep44k) {
		t.Fatalf("带滤波器尾巴的 44.1k 升频应判 upsampled，实际 %s（cutoff=%.0f gap=%.1f cliff=%.1f reasons=%v）",
			v.Level, v.CutoffHz, v.StepGapDB, v.CliffDB, v.Reasons)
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

func TestHighFreqRolloffAloneStaysOK(t *testing.T) {
	// 90 年代模拟母带的形态：内容顶到奈奎斯特，16k 以上自然滚降 40dB。
	// 这是线索不是证据——L3 命中只记一条依据，不能把整代老录音标成可疑。
	sig := shapedNoise(8192, 44100, 43, func(f float64) float64 {
		if f <= 15000 {
			return 1
		}
		return math.Pow(10, -((f-15000)/7000*40)/20)
	})
	v := Analyze(sig, 44100)
	if v.Level != LevelOK {
		t.Fatalf("纯高频滚降应判 ok，实际 %s（hf=%.1f reasons=%v）", v.Level, v.HFAttenuationDB, v.Reasons)
	}
	if !hasReason(v.Reasons, ReasonHFAttenuated) {
		t.Fatalf("高频衰减超过 15dB 应作为线索记下来，实际 %v（hf=%.1f）", v.Reasons, v.HFAttenuationDB)
	}
}

func hasReason(reasons []string, want string) bool {
	for _, r := range reasons {
		if r == want {
			return true
		}
	}
	return false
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

// 两条声道各判一次、取更差：R 有断崖必须报 fake，不能被 L 的 ok 盖掉。
func TestAnalyzeChannelsTakesWorst(t *testing.T) {
	clean := shapedNoise(8192, 44100, 61, brickwall(22000))
	cut := shapedNoise(8192, 44100, 62, brickwall(18000))
	v := analyzeChannels(pcmChannels{clean, cut}, 44100)
	if v.Level != LevelFake {
		t.Fatalf("R 声道有断崖应判 fake，实际 %s（reasons=%v）", v.Level, v.Reasons)
	}
	if v.Channel != "R" {
		t.Fatalf("结论应标在 R 声道，实际 %q", v.Channel)
	}
}

// 单声道化素材的另一路是数字静音：不能因此把整首拖成 unknown。
func TestAnalyzeChannelsSkipsSilentChannel(t *testing.T) {
	clean := shapedNoise(8192, 44100, 63, brickwall(22000))
	v := analyzeChannels(pcmChannels{clean, make([]float64, 8192)}, 44100)
	if v.Level != LevelOK || v.Channel != "L" {
		t.Fatalf("静音声道应被跳过，实际 %s/%q（reasons=%v）", v.Level, v.Channel, v.Reasons)
	}
}

// 两路都没内容时才退回 unknown。
func TestAnalyzeChannelsAllSilent(t *testing.T) {
	v := analyzeChannels(pcmChannels{make([]float64, 8192), make([]float64, 8192)}, 44100)
	if v.Level != LevelUnknown {
		t.Fatalf("两路静音应判 unknown，实际 %s", v.Level)
	}
}

// segOf 造一段「有断崖/干净」的抽样结论，用于测多段合成规则。
func segOf(cut float64, rms float64, seed uint64) SegmentVerdict {
	gain := brickwall(cut)
	if cut <= 0 {
		gain = brickwall(22000)
	}
	return SegmentVerdict{Verdict: Analyze(shapedNoise(8192, 44100, seed, gain), 44100), RMS: rms}
}

// 安静段不能当证据：它高频本来就没内容，拿它判会把真无损冤枉成有损。
func TestDecideSegmentsIgnoresQuietSegment(t *testing.T) {
	segs := []SegmentVerdict{
		segOf(22000, 0.50, 11), // 够响、干净
		segOf(22000, 0.48, 12),
		segOf(16000, 0.02, 13), // 很安静但被砍过：不该参与取证
	}
	if v := DecideSegments(segs); v.Level != LevelOK {
		t.Fatalf("安静段的断崖不该定结论，实际 %s（reasons=%v）", v.Level, v.Reasons)
	}
}

// 取证最差者胜，且与电平高低无关——否则同一文件跑两次会给出不同答案。
func TestDecideSegmentsWorstWinsRegardlessOfLevel(t *testing.T) {
	loudClean := segOf(22000, 0.60, 21)   // 最响的一段恰恰没有断崖
	quieterCut := segOf(18000, 0.40, 22)  // 稍安静、但有断崖
	quietestCut := segOf(17000, 0.35, 23) // 更安静、切得更狠
	segs := []SegmentVerdict{loudClean, quieterCut, quietestCut}
	v := DecideSegments(segs)
	if v.Level != LevelFake {
		t.Fatalf("够响段里有断崖就该判 fake，实际 %s（reasons=%v）", v.Level, v.Reasons)
	}
	// 结论必须来自「有断崖的那两段」，不能是最响的那段（它判 ok）。
	if v.CutoffHz <= 0 || v.CutoffHz >= 20000 {
		t.Fatalf("应取有断崖的那段作为结论，实际 cutoff=%.0f", v.CutoffHz)
	}
}

// 单段断崖可能是「这段内容本来就薄」：只有一段成立时降为 suspect。
func TestDecideSegmentsSingleSegmentDowngraded(t *testing.T) {
	segs := []SegmentVerdict{
		segOf(18000, 0.50, 31), // 唯一有断崖的一段
		segOf(22000, 0.52, 32),
		segOf(22000, 0.49, 33),
		segOf(22000, 0.51, 34),
		segOf(22000, 0.47, 35),
	}
	v := DecideSegments(segs)
	if v.Level != LevelSuspect {
		t.Fatalf("只有一段断崖应降 suspect，实际 %s", v.Level)
	}
	if !hasReasonCode(v.Reasons, ReasonSingleSegment) {
		t.Fatalf("降级要留下 hf_cliff_single 依据，实际 %v", v.Reasons)
	}
}

// 两段成立即确认整轨被砍。
func TestDecideSegmentsQuorumKeepsFake(t *testing.T) {
	segs := []SegmentVerdict{
		segOf(18000, 0.50, 41),
		segOf(18000, 0.52, 42),
		segOf(22000, 0.49, 43),
		segOf(22000, 0.51, 44),
		segOf(22000, 0.47, 45),
	}
	if v := DecideSegments(segs); v.Level != LevelFake {
		t.Fatalf("两段断崖应判 fake，实际 %s（reasons=%v）", v.Level, v.Reasons)
	}
}

// 短文件只抽得出一段时不能要求「两段一致」。
func TestDecideSegmentsSingleSampleKeepsFake(t *testing.T) {
	if v := DecideSegments([]SegmentVerdict{segOf(16000, 0.5, 51)}); v.Level != LevelFake {
		t.Fatalf("只抽出一段时仍应判 fake，实际 %s（reasons=%v）", v.Level, v.Reasons)
	}
}

// 渐变低通：没有 22dB 断崖，但 16-20k 相对 8-12k 缩水近 40dB，要判 suspect。
func TestHFAttenuatedStrongDowngrades(t *testing.T) {
	shelf := func(f float64) float64 {
		switch {
		case f < 12000:
			return 1
		case f < 20000:
			return math.Pow(10, -40.0/20*(f-12000)/8000)
		default:
			return math.Pow(10, -40.0/20)
		}
	}
	v := Analyze(shapedNoise(8192, 44100, 61, shelf), 44100)
	if v.Level != LevelSuspect || !hasReasonCode(v.Reasons, ReasonHFAttenuatedStrong) {
		t.Fatalf("渐变低通应判 suspect/hf_attenuated_strong，实际 %s（reasons=%v，hf=%.1f）",
			v.Level, v.Reasons, v.HFAttenuationDB)
	}
}

// hasReasonCode 是测试侧的判定，与 jobs 里的同构实现分开：判据包不引入 jobs 依赖。
func hasReasonCode(rs []string, code string) bool {
	for _, r := range rs {
		if r == code {
			return true
		}
	}
	return false
}
