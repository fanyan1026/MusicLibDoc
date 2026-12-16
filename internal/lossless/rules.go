package lossless

// 判据阈值表。这里的每个常量都注明来源，避免以后有人凭感觉改动：
//
//   - 断崖/频段滚降/高频衰减的形态定义，取自本机 LosslessChecker 26.825.36
//     的 README_User_中文.md「L1-L5 分析流程」与「分析方法」两节（L3 高频衰减
//     >15dB 记线索、L4b 20kHz 以上能量骤降）。
//   - 具体 dB 数值不是照抄它的 report：那份 243 首真实样本里 L4b 的实测是
//     25.2/26.3dB、L4a 是 22.4/23.8dB，且它把 48k 容器里 22.66k 截止判成无损，
//     口径比我们宽。我们按自己的证据链定值（见下），再用它的报告做回归校准。
//
// 坐标约定不一致的地方必须写清楚，否则两套数字会被混用：
//   - 我们的 CliffDB 是「谱面上相邻 1kHz 窗口的最大落差」；
//   - LosslessChecker 的 hfAttenuation 是「高频段与中高频段的平均能量差」。
//   这是两个量，数值不可互换。

const (
	// frameSize 是 Welch 分帧长度。1024 点在 44.1k 下分辨率约 43Hz，
	// 足够区分 22.05k 与 24k 的台阶（相差近 2kHz）。
	frameSize = 1024

	// minSamples 是能做一次 Welch（至少两帧重叠）的样本数下限。
	minSamples = frameSize * 2

	// naturalEdgeHz：截止点离奈奎斯特不到这个距离时，边缘由采样率本身解释，
	// 不算人为切口。44.1k 容器的天然边界是 22.05k，与容器上限只差零点几 Hz。
	naturalEdgeHz = 800.0

	// edgeSearchHz 是找断崖的起点。更低的频段本来就有自然起伏（人声与器乐的
	// 谐波包络），拿那里的落差当断崖会大量误判；5kHz 起是「高频」的地板。
	edgeSearchHz = 5000.0

	// voidAboveDB 要求截止点上方真的是空区：上方 400Hz-3kHz 的平均电平要比
	// 下方 2kHz 低这么多，否则只是音乐里某个频段恰好没有乐器。
	voidAboveDB = 20.0

	// cliffWindowHz 是计算断崖落差时的对比窗宽。取 500Hz 而不是 1kHz：
	// 实测 2003 年重制的 80 年代录音在 19.5k-20.5k 是 -77→-88→-99（约 11dB/500Hz），
	// 老模拟母带的自然滚降就这个斜率，1kHz 窗口会把它们全判成断崖。
	// 真正 MP3/AAC 转码在切口处是 300Hz 内掉 30dB 以上，500Hz 窗口照样抓得住。
	cliffWindowHz = 500.0

	// cliffMinDB 是判「断崖」的最小落差。LosslessChecker 的 L4b 实测值
	// 25.2/26.3dB 都在 22dB 以上；取 22dB 留出降级余量，低码率转码远高于此。
	cliffMinDB = 22.0

	// fakeLowerHz：截止点低于 15.8kHz 时，源头不是「44.1k 升频」而是真被
	// 有损编码砍过（MP3 128k 约 16k、AAC 常见 15-16k）。
	fakeLowerHz = 15800.0

	// fakeUpperHz：截止点高于 21.5kHz 的断崖更像「源头是 44.1k 的 22.05k 天然
	// 边界」，不能算有损，最多记升频线索。
	fakeUpperHz = 21500.0

	// stepHz44k/stepHz48k/stepHz32k 是「升频台阶」的标准频点：
	// 44.1k→48k 的台阶落在 22.05k，48k→96k 落在 24k，32k→48k 落在 16k。
	stepHz44k = 22050.0
	stepHz48k = 24000.0
	stepHz32k = 16000.0

	// stepTolHz 是判「这就是台阶」的容差：44.1k 上采样到 48k 后，重采样滤波器
	// 会让切口漂几十到几百 Hz，容差太紧会漏判。
	stepTolHz = 300.0

	// stepHintTolHz 是「疑似台阶」的宽容差。落在 300-900Hz 区间内的截止，
	// 既可能是重采样滤波器的尾巴，也可能是有损编码恰好切在这里，
	// 只给线索不给结论。
	stepHintTolHz = 900.0

	// stepGapMinDB 是「台阶两侧 2kHz 平均能量差」的判定值。真升频在这一步会差出
	// 10dB 以上（实测 44.1k→96k 的样本 20-21.8k 约 -76dB、22.3-24k 约 -88dB）；
	// 自然延伸到奈奎斯特的真无损两侧基本持平。
	stepGapMinDB = 10.0

	// stepGapHintMinDB 是同一量的线索阈值：6-10dB 之间只记线索。
	stepGapHintMinDB = 6.0

	// hfAttenSuspectDB 是 L3「高频衰减」的线索阈值（LosslessChecker 同值 15dB）。
	// 注意它衡量的是「高频整体缩水」，不是断崖：命中只在依据里记一条，
	// 不改变结论（与它的口径一致——L3 是软标记）。实测 90 年代模拟母带
	// 16k 以上普遍有 20dB 以上滚降，拿它降级会把整代老录音全标成可疑。
	hfAttenSuspectDB = 15.0

	// hfAttenStrongSuspectDB 是「高频基本没了」的阈值，命中降为 suspect。
	// 与 15dB 的线索阀分开：90 年代母带的自然滚降集中在 20-25dB，落在
	// 15-25 区间只记线索；≥28dB 说明 16-20k 相对 8-12k 缩水近 30dB，
	// 实测真无损 ok 组 P99 是 29.2、而渐变低通样本（19k 只剩 −80dB）是 27.9，
	// 取 28 能把「渐变低通」捞出来而不动暗母带。
	hfAttenStrongSuspectDB = 28.0

	// hfHighLow/hfHighHigh 是计算 L3 衰减的两个频段：8-12kHz 对 16-20kHz。
	hfHighLow  = 12000.0
	hfHighHigh = 16000.0
	hfRefLow   = 8000.0
	// 20kHz 是 L3 的频段上界；超出奈奎斯特时自动收窄。
	hfRefHigh = 20000.0

	// segMinRelRMS 是「这一段算不算有内容」的相对电平门槛：低于最响段
	// 的这个比例就不参与取证。安静段落（前奏、间奏、纯氛围段）高频本来
	// 就薄，用它判会把真无损冤枉成有损。
	segMinRelRMS = 0.3

	// fakeQuorum 是判 fake 需要的最少独立采样段数。单段断崖可能是「这段
	// 内容本来就薄」，两段以上才说明整轨被砍。三段抽样的年代这条等于
	// 「2/3 段」，五段抽样后是「2/5 段」——仍然要求同一现象在两个互不
	// 相邻的位置重复出现。
	fakeQuorum = 2
)
