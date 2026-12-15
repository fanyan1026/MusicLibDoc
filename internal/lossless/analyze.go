package lossless

// 真假无损判据：只吃「单声道 PCM 样本 + 采样率」，不碰文件、不调 ffmpeg。
// 这样判据可以在 CI 上用合成信号钉死，出问题一定是算法错，不是环境差。
//
// 边缘检测走 LosslessChecker 的 L2 思路（"扫描频谱找到高频能量突然消失的
// 位置"），而不是"先估噪声底再找最后一个有信号的 bin"：后者遇到 22.05k 的
// 天然陡边时，锐边在短帧里必然产生谱泄漏，噪声底会被泄漏抬高，反而把
// 真无损判成有断崖。改成"找最大落差"之后，判据只关心落差本身和落差之后
// 是否真的空了，完全绕开噪声底估计。
//
// 判定顺序（硬证据定结论，软线索只降级）：
//   1. 内容止于 44.1k 的天然边界、但容器是 48k 以上 → 升频（upsampled）
//   2. 截止点低于 21.5k 且有 22dB 以上断崖 → 有损转码（fake）
//   3. 高频 8-12k 到 16-20k 整体衰减超过 15dB → 线索（suspect）
//   4. 其余 ok

import "math"

// 判定等级。前四是结论，unknown 表示「这份样本不足以判断」。
const (
	LevelOK        = "ok"
	LevelSuspect   = "suspect"
	LevelUpsampled = "upsampled"
	LevelFake      = "fake"
	LevelUnknown   = "unknown"
)

// 原因码。与判定等级分开：等级决定界面怎么标红，原因码决定说明怎么写。
const (
	ReasonCliff          = "hf_cliff"           // 高频断崖
	ReasonStep44k        = "upsample_step_22k"  // 内容止于 22.05k，容器却是 48k 以上
	ReasonStepHint       = "upsample_step_hint" // 截止点靠近 22.05k 但不够确定
	ReasonStep48k        = "upsample_step_24k"  // 内容止于 24k，容器却是 96k
	ReasonStep32k        = "upsample_step_16k"  // 内容止于 16k，容器却是 48k 以上
	ReasonHFAttenuated   = "hf_attenuated"      // L3：高频整体缩水
	ReasonBitDepthPadded = "bit_depth_padded"   // 低位恒零：16bit 内容冒充 24bit
	ReasonLossyContainer = "lossy_container"    // L1：容器真身就是有损编码
	ReasonTooShort       = "too_short"
	ReasonNoSignal       = "no_signal"
	ReasonBadRate        = "bad_rate"
)

// Verdict 是一次判定的完整结果。数值字段即使判定为 ok 也保留，
// 供界面画参考线和后续校准阈值。
type Verdict struct {
	Level           string
	CutoffHz        float64 // -1 表示没检出（内容一直延伸到奈奎斯特）
	NyquistHz       float64
	HFAttenuationDB float64
	CliffDB         float64
	// StepGapDB 是 22.05k 两侧 2kHz 的平均能量差（仅容器 ≥48k 时计算）；
	// StepGap48DB 是 24k 两侧的同一量（仅容器 ≥96k 时计算）。
	StepGapDB   float64
	StepGap48DB float64
	// EffectiveBits 是位深检测得到的有效位深；0 表示没测或不适用。
	EffectiveBits int
	Reasons       []string
}

// Analyze 判断单声道样本的真假无损。rate 必须是文件自己的原生采样率：
// 统一重采样会抹掉「44.1k 升到 48k」这条最强证据。
func Analyze(samples []float64, rate int) Verdict {
	v := Verdict{Level: LevelUnknown, CutoffHz: -1}
	if rate <= 0 {
		v.Reasons = append(v.Reasons, ReasonBadRate)
		return v
	}
	v.NyquistHz = float64(rate) / 2
	if len(samples) < minSamples {
		v.Reasons = append(v.Reasons, ReasonTooShort)
		return v
	}
	if rms(samples) < 1e-6 {
		v.Reasons = append(v.Reasons, ReasonNoSignal)
		return v
	}

	win := hannWindow(frameSize)
	db := welchDB(samples, frameSize, win)
	if len(db) < 8 {
		v.Reasons = append(v.Reasons, ReasonTooShort)
		return v
	}
	smooth := smoothDB(db, 3)
	binHz := float64(rate) / float64(frameSize)

	edgeHz, cliff := findEdge(smooth, binHz, v.NyquistHz)
	v.CliffDB = cliff
	switch {
	case cliff < cliffMinDB:
		// 没有断崖：内容一路延伸到奈奎斯特。
	case v.NyquistHz-edgeHz <= naturalEdgeHz:
		// 落差就在容器自己的上限上：44.1k 音乐的 22.05k 天然边界，
		// 不排除这条会让全库真无损都被判成有断崖。
	default:
		v.CutoffHz = edgeHz
	}

	v.HFAttenuationDB = hfAttenuationDB(smooth, binHz, v.NyquistHz)
	// 台阶两侧能量差：只在容器采样率高于台阶频点时才计算。
	if v.NyquistHz >= 23500 {
		v.StepGapDB = stepGapDB(smooth, binHz, stepHz44k, v.NyquistHz)
	}
	if v.NyquistHz >= 46000 {
		v.StepGap48DB = stepGapDB(smooth, binHz, stepHz48k, v.NyquistHz)
	}
	v.Level, v.Reasons = classify(v)
	return v
}

// stepGapDB 求「台阶两侧 2kHz 的平均能量差」：split 以下 250Hz-2kHz 的均值
// 减 split 以上 250Hz-2kHz 的均值。真升频在这一步会差出 10dB 以上，
// 自然延伸到奈奎斯特的真无损两侧基本持平。
func stepGapDB(smooth []float64, binHz, split, nyq float64) float64 {
	belowLo, belowHi := split-2000, split-250
	aboveLo := split + 250
	aboveHi := math.Min(split+2000, nyq-500)
	if aboveHi <= aboveLo+500 {
		return 0
	}
	return bandMeanDB(smooth, binHz, belowLo, belowHi) - bandMeanDB(smooth, binHz, aboveLo, aboveHi)
}

// classify 按「先硬证据、后线索」的顺序给结论。
func classify(v Verdict) (string, []string) {
	nyq := v.NyquistHz

	// 台阶：内容止于 22.05k/24k，容器却更高。这一步必须排在「没有断崖就判 ok」
	// 之前——升频样本经过重采样滤波器，断崖可能只剩 9dB、CutoffHz=-1。
	if lv, rs := classifyStepGap(v); lv != "" {
		return lv, rs
	}

	if v.CutoffHz < 0 {
		// 内容一路延伸到奈奎斯特：真无损的典型形态。L3 高频衰减只作线索记录，
		// 不降级——90 年代模拟母带在 16k 以上本来就有 20dB 以上的自然滚降，
		// 拿它下调结论会把整代老录音全标成可疑（LosslessChecker 的 L3 也只是
		// 「记入高级分析依据」，不改判定）。
		if v.HFAttenuationDB > hfAttenSuspectDB {
			return LevelOK, []string{ReasonHFAttenuated}
		}
		return LevelOK, nil
	}

	// 截止点正好落在 22.05k（44.1k 升 48k/96k）或 24k（48k 升 96k）：升频。
	if lv, rs := classifyCutoffOnStep(v, nyq); lv != "" {
		return lv, rs
	}

	// 断崖：截止点明显低于容器能容纳的上限 → 源头是被砍过的。
	if v.CutoffHz < fakeUpperHz {
		return LevelFake, []string{ReasonCliff}
	}

	// 截止点落在 21.5k-奈奎斯特之间：多半是 44.1k 内容平滑上采样留下的边缘，
	// 只算线索；叠加 L3 高频衰减时仍停在 suspect。
	var reasons []string
	if v.CliffDB >= cliffMinDB {
		reasons = append(reasons, ReasonCliff)
	}
	if v.HFAttenuationDB > hfAttenSuspectDB {
		reasons = append(reasons, ReasonHFAttenuated)
	}
	return LevelSuspect, reasons
}

// classifyStepGap 用「台阶两侧能量差」识别带重采样滤波器尾巴的升频。
// 只在「没检出截止」或「截止正好压在台阶上」时启用：截止在 22.6k 这种偏离
// 台阶的位置，两侧能量差会被台阶上方那段内容抬高，交给容差分支更准。
// 返回空字符串表示这条规则不适用。
func classifyStepGap(v Verdict) (string, []string) {
	onStep := v.CutoffHz < 0 || math.Abs(v.CutoffHz-stepHz44k) <= stepTolHz
	if !onStep {
		return "", nil
	}
	if v.NyquistHz >= 23500 && v.StepGapDB >= stepGapMinDB {
		return LevelUpsampled, []string{ReasonStep44k}
	}
	if v.NyquistHz >= 46000 && v.StepGap48DB >= stepGapMinDB {
		return LevelUpsampled, []string{ReasonStep48k}
	}
	if v.NyquistHz >= 23500 && v.StepGapDB >= stepGapHintMinDB {
		return LevelSuspect, []string{ReasonStepHint}
	}
	return "", nil
}

// classifyCutoffOnStep 判「截止点正好压在某个标准台阶上」的升频，含容差灰区。
func classifyCutoffOnStep(v Verdict, nyq float64) (string, []string) {
	if nyq >= 23500 && v.CutoffHz >= 21000 {
		if math.Abs(v.CutoffHz-stepHz44k) <= stepTolHz {
			return LevelUpsampled, []string{ReasonStep44k}
		}
		if math.Abs(v.CutoffHz-stepHz44k) <= stepHintTolHz {
			return LevelSuspect, []string{ReasonStepHint}
		}
	}
	if nyq >= 46000 && v.CutoffHz >= 23000 && math.Abs(v.CutoffHz-stepHz48k) <= stepTolHz {
		return LevelUpsampled, []string{ReasonStep48k}
	}
	if nyq >= 23500 && v.CutoffHz >= 15000 && v.CutoffHz <= 17000 && math.Abs(v.CutoffHz-stepHz32k) <= stepTolHz {
		return LevelUpsampled, []string{ReasonStep32k}
	}
	return "", nil
}

func rms(samples []float64) float64 {
	if len(samples) == 0 {
		return 0
	}
	sum := 0.0
	for _, s := range samples {
		sum += s * s
	}
	return math.Sqrt(sum / float64(len(samples)))
}

// smoothDB 做 3 点滑动平均。单次 Welch 后相邻 bin 仍有 ±3dB 级别的随机起伏，
// 不平滑会让「断崖落差」被相邻两个 bin 的起伏放大成假断崖。
func smoothDB(db []float64, width int) []float64 {
	out := make([]float64, len(db))
	if width <= 1 || len(db) < width {
		copy(out, db)
		return out
	}
	half := width / 2
	for i := range db {
		lo, hi := i-half, i+half
		if lo < 0 {
			lo = 0
		}
		if hi > len(db)-1 {
			hi = len(db) - 1
		}
		sum := 0.0
		for k := lo; k <= hi; k++ {
			sum += db[k]
		}
		out[i] = sum / float64(hi-lo+1)
	}
	return out
}

// findEdge 找出谱面上落差最大的位置，返回 (位置Hz, 落差dB)。
// 落差用「这一点与它上方 1kHz 窗口内最低点」的差来算。
//
// 只认「上面真的空了」的落差：要求截止点上方 400Hz-3kHz 的平均电平比下方
// 2kHz 内的平均电平低 voidAboveDB 以上。否则只是音乐里的局部凹陷（某个频段
// 恰好没有乐器），不能当截止。
func findEdge(smooth []float64, binHz, nyq float64) (float64, float64) {
	win := int(math.Round(cliffWindowHz / binHz))
	if win < 1 {
		win = 1
	}
	start := int(edgeSearchHz / binHz)
	bestHz, bestDrop := 0.0, 0.0
	for i := start; i < len(smooth)-1; i++ {
		lo := math.Inf(1)
		for k := i + 1; k < len(smooth) && k <= i+win; k++ {
			if smooth[k] < lo {
				lo = smooth[k]
			}
		}
		if math.IsInf(lo, 1) {
			break
		}
		drop := smooth[i] - lo
		if drop <= bestDrop {
			continue
		}
		hz := float64(i) * binHz
		// 落差上方必须是「空区」：拿上方 400Hz-3kHz 的均值与下方 2kHz 的均值比。
		above := bandMeanDB(smooth, binHz, hz+400, math.Min(hz+3000, nyq))
		below := bandMeanDB(smooth, binHz, math.Max(0, hz-2000), hz-200)
		if above > below-voidAboveDB {
			continue
		}
		bestHz, bestDrop = hz, drop
	}
	return bestHz, bestDrop
}

// hfAttenuationDB 是 L3 口径：16-20kHz 的平均电平相对 8-12kHz 低多少 dB。
// 奈奎斯特不够高时返回 0（测不了就不给线索）；上界收窄到「容器能给的上限」。
func hfAttenuationDB(smooth []float64, binHz, nyq float64) float64 {
	hiTop := math.Min(hfRefHigh, nyq-1000)
	if hiTop < hfHighHigh+500 {
		return 0
	}
	hiBand := bandMeanDB(smooth, binHz, hfHighHigh, hiTop)
	refBand := bandMeanDB(smooth, binHz, hfRefLow, hfHighLow)
	return refBand - hiBand
}

// bandMeanDB 求 [lo,hi) 内各 bin 的 dB 均值。这里只关心「整段整体低了多少」，
// 用 dB 的算术平均即可，不需要功率域的精确平均。
func bandMeanDB(smooth []float64, binHz, lo, hi float64) float64 {
	from := int(lo / binHz)
	to := int(hi / binHz)
	if from < 0 {
		from = 0
	}
	if to > len(smooth) {
		to = len(smooth)
	}
	if to <= from {
		return -300
	}
	sum := 0.0
	for i := from; i < to; i++ {
		sum += smooth[i]
	}
	return sum / float64(to-from)
}
