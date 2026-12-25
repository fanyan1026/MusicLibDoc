// Package lossless 实现无损音频检测、频谱分析与判定。
package lossless

// 真假无损判据：只吃「PCM 样本 + 采样率」，不碰文件、不调 ffmpeg。
// 这样判据可以在 CI 上用合成信号钉死，出问题一定是算法错，不是环境差。
//
// 判据本身只处理一条声道，多声道由 analyzeChannels 逐条判完取最差——
// 左右反相的段落一旦下混会互相抵消，凭空造出断崖，所以不能先混再判。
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
	// ReasonSingleSegment：只有一段查出断崖。单段断崖可能只是「这段内容本来就
	// 薄」，不到 fake 的门槛（fakeQuorum），降为 suspect 并留下这条依据。
	ReasonSingleSegment = "hf_cliff_single"
	// ReasonHFAttenuatedStrong：没有断崖，但 16-20k 相对 8-12k 缩水超过
	// hfAttenStrongSuspectDB。典型是「渐变低通」——滤器尾巴把高频抹平，
	// 找不到 22dB 断崖，但 19k 以上确实只剩噪声底（实测 −80dB）。
	ReasonHFAttenuatedStrong = "hf_attenuated_strong"
	// ReasonAlbumMixedSource：同专辑里有确定有损/升频的曲目，而这一首判 ok。
	// 只作线索：混源专辑里剩下的往往来自另一份来源，单曲证据不足以改结论，
	// 但这类最值得人工复核（实测 75 张混源专辑、792 首 ok）。
	ReasonAlbumMixedSource = "album_mixed_source"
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
	// Channel 是这条结论出自哪条声道（"L"/"R"）。单声道源被解成两路相同
	// 样本时，两路结论一致，固定记为 "L"。
	Channel string
	Reasons []string
	// ContainerChannels/ContainerBits 是容器声明（由 Probe 从 ffprobe 填）。
	// 判据本身不看这两个值，但它们决定了「这份结论的适用范围」：多声道源
	// 被下混成两路时，5.1 声道的反相相消会凭空造出断崖，界面上要能看见
	// 「这是从 6 声道下混来的结论」。
	ContainerChannels int
	ContainerBits     int
}

// pcmChannels 是一段解码结果的各声道样本（等长，按 L、R 顺序）。
type pcmChannels [][]float64

// analyzeChannels 对每条声道各判一次，取结论最严重的那条。
// 无信号或过短的声道没有可比性，直接跳过：单声道化素材的另一路常是
// 数字静音，拿它当「最差」会把整首拖成 unknown。
func analyzeChannels(chs pcmChannels, rate int) Verdict {
	var worst Verdict
	worstRank := 0
	var silent Verdict
	haveSilent := false
	for i, ch := range chs {
		v := Analyze(ch, rate)
		if v.Level == LevelUnknown {
			if !haveSilent {
				silent, haveSilent = v, true
			}
			continue
		}
		if r := levelRank(v.Level); r > worstRank {
			worst, worstRank = v, r
			worst.Channel = channelName(i)
		}
	}
	if worstRank > 0 {
		return worst
	}
	if haveSilent {
		return silent
	}
	return Verdict{Level: LevelUnknown, CutoffHz: -1}
}

// levelRank 给判定等级排严重度：合并多声道时只认更差的那条。
func levelRank(level string) int {
	switch level {
	case LevelFake:
		return 4
	case LevelUpsampled:
		return 3
	case LevelSuspect:
		return 2
	case LevelOK:
		return 1
	}
	return 0
}

// channelName 把声道下标换成界面能懂的名字。解码统一输出两路，不会更多。
func channelName(i int) string {
	if i == 1 {
		return "R"
	}
	return "L"
}

// SegmentVerdict 是一段抽样解码的结论与电平。各段先独立判定，再在这里合成；
// 「哪一段说了算」必须有确定规则，否则同一文件跑两次会给出不同答案——
// 实测过：最响两段的 RMS 只差 0.1% 时，按电平选段接近抽签（同一首 21.2k 墙
// 的歌，一次 ok 一次 fake）。
type SegmentVerdict struct {
	Verdict Verdict
	RMS     float64
}

// DecideSegments 从多段结论合成一首的最终判定：
//
//  1. 只在「够响」的段里取证：RMS ≥ segMinRelRMS × 最大段 RMS。安静段落
//     高频本来就没有内容，拿它当证据会把真无损冤枉成有损。
//  2. 够响段里取结论最差者（同级比 CliffDB），不再按电平选——电平高低与
//     「有没有断崖」无关，按电平选等于抽签。
//  3. fake 需 fakeQuorum 段独立成立；只有一段查出断崖的降为 suspect：
//     单段断崖可能只是恰好抽到「这一段内容本来就薄」，两段以上才能确认
//     整轨被砍。沈虫虫《可能的夏天》是 2/3 段有 21.2k 墙 → 仍判 fake；
//     王力宏《感情是舞台》只有 1 段过 22dB → 降 suspect，不再靠压线定罪。
func DecideSegments(segs []SegmentVerdict) Verdict {
	return decideSegments(segs, len(segs))
}

// decideSegments 是带「预期抽段数」的合成入口：Probe 抽了 expected 段，
// 其中可能有少数段解码失败（segs 比 expected 少）。fake 的 quorum 只能因
// 短文件（expected < fakeQuorum）而缩小，绝不能因为部分段解码失败缩水。
func decideSegments(segs []SegmentVerdict, expected int) Verdict {
	if len(segs) == 0 {
		return Verdict{Level: LevelUnknown, CutoffHz: -1}
	}
	maxRMS := 0.0
	for _, s := range segs {
		if s.RMS > maxRMS {
			maxRMS = s.RMS
		}
	}
	thr := maxRMS * segMinRelRMS
	loud := make([]SegmentVerdict, 0, len(segs))
	for _, s := range segs {
		if s.RMS > 0 && s.RMS >= thr {
			loud = append(loud, s)
		}
	}
	if len(loud) == 0 {
		// 整首都在阈值以下（极安静素材）：退回全部段，至少还能给出一个结论。
		loud = segs
	}

	best := loud[0]
	for _, s := range loud[1:] {
		if worseThan(s.Verdict, best.Verdict) {
			best = s
		}
	}
	v := best.Verdict
	v.Reasons = dedupReasons(v.Reasons)

	if v.Level == LevelFake {
		n := 0
		for _, s := range loud {
			if s.Verdict.Level == LevelFake {
				n++
			}
		}
		// 段数不够时不能要求凑够 fakeQuorum：短文件只抽得出一两段，
		// 「两段一致」在物理上不可得，硬要求会把它们全降成 suspect。
		// 注意用「预期抽段数」而不是成功段数：预期 3 段只解出 1 段是解码
		// 不完整，不能被误当成短文件而降低 quorum。
		quorum := fakeQuorum
		if expected > 0 && expected < quorum {
			quorum = expected
		}
		if n < quorum {
			v.Level = LevelSuspect
			v.Reasons = dedupReasons(append(v.Reasons, ReasonSingleSegment))
		}
	}
	return v
}

// worseThan 报告 a 是否比 b 更差。等级优先，同等级比断崖落差，再比截止高低
// （更低=切得更多）。
func worseThan(a, b Verdict) bool {
	if ra, rb := levelRank(a.Level), levelRank(b.Level); ra != rb {
		return ra > rb
	}
	if a.CliffDB != b.CliffDB {
		return a.CliffDB > b.CliffDB
	}
	if a.CutoffHz > 0 && b.CutoffHz > 0 && a.CutoffHz != b.CutoffHz {
		return a.CutoffHz < b.CutoffHz
	}
	return false
}

// dedupReasons 去掉重复原因码，保持首次出现的顺序。
func dedupReasons(in []string) []string {
	if len(in) < 2 {
		return in
	}
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, r := range in {
		if seen[r] {
			continue
		}
		seen[r] = true
		out = append(out, r)
	}
	return out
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
		//
		// 但「缩水到 28dB 以上」是另一回事：那不是滚降，是高频基本没了。
		// 这类是渐变低通（滤器尾巴长、没有 22dB 断崖），实测 19k 只剩 −80dB，
		// 断崖判据看不见它，只能靠这一档捞出来，降为 suspect。
		if v.HFAttenuationDB >= hfAttenStrongSuspectDB {
			return LevelSuspect, []string{ReasonHFAttenuatedStrong}
		}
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
