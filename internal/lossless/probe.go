package lossless

// 从文件到结论的那一层：ffprobe 读容器声明、ffmpeg 抽段解码成 PCM、
// 再交给 Analyze。这一层刻意不整首解码——全库扫描时整首解码 5 分钟的歌要
// 几十秒，抽 3 段各 8 秒就够看清高频形态。

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/avio"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

const (
	// segSeconds/segCount 是抽段参数：5 段各 8 秒，覆盖整曲的分布。
	// 三段时代只覆盖 4% 时长（212 秒的曲子抽 24 秒），「中途换源」「后半段
	// 是盗版源」这类必然漏；五段并且首尾都取（见 segmentStarts）后，
	// 拼接处的台阶有一段必然落在坏半边。
	segSeconds = 8
	segCount   = 5

	// segStartMargin/segEndMargin 是取样区距曲首/曲尾的最小间隔。
	// 开头常是前奏（本来就没有高频），结尾常是淡出（会造成假的「HF 极差」），
	// 两头各让开 10 秒，段位全部落在「主体」里。
	segStartMargin = 10.0
	segEndMargin   = 10.0

	// decodeTimeout 是单段解码上限。8 秒音频在 NAS 上是秒级，超时说明文件异常
	// 或者磁盘在掉盘，直接放弃这首而不是把任务挂住。
	decodeTimeout = 45 * time.Second

	// probeTimeout 是 ffprobe 读容器头的上限。
	probeTimeout = 20 * time.Second

	// bitDepthSeconds 是位深检测解码的时长。1 秒足够拿到几十万样本，
	// 尾零分布稳定；再长只是白花时间。
	bitDepthSeconds = 1.0

	// dsdAnalysisRate 是 DSD 解码后的分析采样率。DSD64 原生 2.8224MHz，
	// 8 秒两声道要 90MB，三路并发会把 NAS 内存打满；DSD 的实际音乐内容
	// 远低于 88.2k，降到 176.4k 不影响 22.05k/24k 台阶判据。
	dsdAnalysisRate = 176400

	// maxPcmAnalysisRate 是普通 PCM 允许的最高容器声明采样率。DSD（DSD64/128）
	// 原生 2.8MHz/5.6MHz 不走这个上限，由 analysisRate 降到 176.4k 分析。该上限与
	// maxSegmentAnalysisBytes 单段内存口径对齐：按 8 秒、立体声、20B/帧反推，超过
	// 这里的采样率段内存会超 96MB，直接判为不可分析，避免采样率阈值与内存阈值两套
	// 口径互相矛盾。常见 352.8k/384k DXD 母带仍在范围内。
	maxPcmAnalysisRate = 600000

	// maxSegmentAnalysisBytes 是单段分析的内存峰值上限，同时覆盖两段内存：
	// ffmpeg 管道里的 s16 原始交错缓冲（立体声 4B/帧），以及解码后两路 float64
	// 分析数据（2 声道 × 8B/帧 = 16B/帧），合计 20B/帧。只按 s16 原始字节估算
	// 会漏掉 float64 那一份，超高率段在低内存 NAS 上仍可能 OOM。
	maxSegmentAnalysisBytes = 96 * 1024 * 1024
)

// Params 是容器声明的参数。Bits 是标称位深，0 表示容器没写（多为有损格式）。
type Params struct {
	Codec    string
	Rate     int
	Channels int
	Bits     int
	Duration float64
}

// lossyCodecs 是「天生有损」的编码名。命中即判有损，不需要看频谱
// （LosslessChecker 的 L1 格式识别同一思路：MP3 改名成 .flac 也认得出）。
var lossyCodecs = map[string]bool{
	"mp3": true, "mp2": true, "aac": true, "ac3": true, "eac3": true,
	"opus": true, "vorbis": true, "wma": true, "wmapro": true, "wmav2": true,
	"atrac3": true, "atrac3p": true, "dts": true, "truehd": true,
	"mp1": true, "amr_nb": true, "amr_wb": true, "cook": true, "qma": true,
}

// ProbeParams 用 ffprobe 读容器声明。这里走 ffprobe 而不是本项目的 media.ReadAudio：
// media 按扩展名分派解析器，一个 MP3 改名成 .flac 会直接报读头失败，
// 而这里要的是文件真实编码，才能做 L1。
func ProbeParams(ffprobePath, file string) (Params, error) {
	return ProbeParamsContext(context.Background(), ffprobePath, file)
}

// ProbeParamsContext 与 ProbeParams 相同，ffprobe 进程响应 ctx 取消/超时。
func ProbeParamsContext(ctx context.Context, ffprobePath, file string) (Params, error) {
	out, err := avio.RunContext(ctx, ffprobePath, probeTimeout,
		"-v", "error",
		"-select_streams", "a:0",
		"-show_entries", "stream=codec_name,sample_rate,channels,bits_per_raw_sample,bits_per_sample,duration:format=duration",
		"-of", "json",
		file,
	)
	if len(out) == 0 {
		return Params{}, fmt.Errorf("ffprobe 没有输出：%v", err)
	}
	var raw struct {
		Streams []struct {
			CodecName        string  `json:"codec_name"`
			SampleRate       flexStr `json:"sample_rate"`
			Channels         int     `json:"channels"`
			BitsPerRawSample flexStr `json:"bits_per_raw_sample"`
			BitsPerSample    flexStr `json:"bits_per_sample"`
			Duration         flexStr `json:"duration"`
		} `json:"streams"`
		Format struct {
			Duration flexStr `json:"duration"`
		} `json:"format"`
	}
	if e := json.Unmarshal(out, &raw); e != nil {
		return Params{}, fmt.Errorf("解析 ffprobe 输出失败：%w", e)
	}
	if len(raw.Streams) == 0 {
		return Params{}, fmt.Errorf("文件里没有音频流")
	}
	s := raw.Streams[0]
	p := Params{
		Codec:    strings.ToLower(strings.TrimSpace(s.CodecName)),
		Rate:     atoiSafe(string(s.SampleRate)),
		Channels: s.Channels,
		Bits:     atoiSafe(string(s.BitsPerRawSample)),
	}
	if p.Bits == 0 {
		p.Bits = atoiSafe(string(s.BitsPerSample))
	}
	p.Duration = atofSafe(string(raw.Format.Duration))
	if p.Duration <= 0 {
		p.Duration = atofSafe(string(s.Duration))
	}
	return p, nil
}

// flexStr 兼容 ffprobe 的两种输出：有的字段是数字（"sample_rate": 44100），
// 有的是字符串（"duration": "11.9"）。统一按字符串收，再按需转换。
type flexStr string

func (f *flexStr) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "null" {
		*f = ""
		return nil
	}
	*f = flexStr(strings.Trim(s, `"`))
	return nil
}

// Probe 完整分析一个文件：容器真身 → 抽段看频谱 → 24/32bit 再查位深注水。
// 兼容包装：内部使用 context.Background()，需要取消的调用方走 ProbeContext。
func Probe(ffmpegPath, ffprobePath, file string) (Verdict, error) {
	return ProbeContext(context.Background(), ffmpegPath, ffprobePath, file)
}

// ProbeContext 与 Probe 相同，但 ffprobe/ffmpeg 全链路受 ctx 取消控制：
// 任务取消时杀掉正在运行的子进程并立即返回 ctx.Err()，不再占用批次槽位。
//
// 返回值里的 error 只表示「这次没做成」（ffprobe/ffmpeg 不可用、文件读不动），
// 判断结论本身永远通过 Verdict 返回，不要用 error 表达「判不出来」。
func ProbeContext(ctx context.Context, ffmpegPath, ffprobePath, file string) (Verdict, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	vUnknown := Verdict{Level: LevelUnknown, CutoffHz: -1}
	if err := ctx.Err(); err != nil {
		return vUnknown, err
	}
	p, err := ProbeParamsContext(ctx, ffprobePath, file)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return vUnknown, ctxErr
		}
		return vUnknown, err
	}
	v := Verdict{Level: LevelUnknown, CutoffHz: -1, NyquistHz: float64(p.Rate) / 2}

	// L1：容器真身是有损编码，频谱都不用看。
	if lossyCodecs[p.Codec] {
		v.Level = LevelFake
		v.Reasons = []string{ReasonLossyContainer}
		return v, nil
	}
	if p.Rate <= 0 || p.Duration <= 0 {
		v.Reasons = []string{ReasonNoSignal}
		return v, fmt.Errorf("容器没有可用的采样率/时长")
	}
	// DSD 由 analysisRate 降到 176.4k 分析，豁免采样率上限；普通 PCM 超过
	// maxPcmAnalysisRate 视为伪造/损坏，单段内存仍由 maxSegmentAnalysisBytes 兜底。
	if rejectRate(p) {
		v.Reasons = append(v.Reasons, ReasonBadRate)
		return v, fmt.Errorf("采样率 %dHz 超过分析上限 %dHz", p.Rate, maxPcmAnalysisRate)
	}

	starts := segmentStarts(p.Duration, segCount)
	// DSD 降到 176.4k 分析，其余格式保持原生采样率。
	effRate := effectiveRate(p)
	v.NyquistHz = float64(effRate) / 2
	segs, err := analyzeSegmentsContext(ctx, ffmpegPath, file, starts, p.Rate, analysisRate(p), effRate)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return v, ctxErr
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return v, err
		}
		return v, err
	}
	v = decideSegments(segs, len(starts))
	v.NyquistHz = float64(effRate) / 2
	v.ContainerChannels = p.Channels
	v.ContainerBits = p.Bits

	// 位深注水：只对 20–32bit、且不是 DSD 的文件查。>32bit（如 64bit 浮点）
	// 解码容器是 s32le，按 64bit 统计尾零没有意义，直接跳过。
	if p.Bits >= 20 && p.Bits <= 32 && !isDSDCodec(p.Codec) {
		eff, padded, err := probeBitDepthAcrossSegmentsContext(ctx, ffmpegPath, file, p.Bits, starts)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return v, ctxErr
			}
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return v, err
			}
		} else if padded {
			v.Reasons = append(v.Reasons, ReasonBitDepthPadded)
			if v.Level == LevelOK || v.Level == LevelSuspect {
				v.Level = LevelUpsampled
			}
			v.EffectiveBits = eff
		}
	}
	if err := ctx.Err(); err != nil {
		return v, err
	}
	return v, nil
}

// analyzeSegments 逐段解码并独立判定，返回每段结论与电平，交给 DecideSegments 合成。
// 每段都判、都留着——「哪一段说了算」不是这一层的职责。
func analyzeSegmentsContext(ctx context.Context, ffmpegPath, file string, starts []float64, nativeRate, outRate, effRate int) ([]SegmentVerdict, error) {
	segs := make([]SegmentVerdict, 0, len(starts))
	var lastErr error
	for _, st := range starts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		chs, err := decodeSegmentContext(ctx, ffmpegPath, file, nativeRate, outRate, st, segSeconds)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return nil, err
			}
			lastErr = err
			continue
		}
		segs = append(segs, SegmentVerdict{
			Verdict: analyzeChannels(chs, effRate),
			RMS:     chs.maxRMS(),
		})
	}
	if len(segs) == 0 {
		return nil, fmt.Errorf("所有采样段都没解出来：%v", lastErr)
	}
	// 正常文件应当有 fakeQuorum 段可作证；抽了多段却只解出一段时，
	// 不能把成功段数当成预期抽段数去缩 quorum，否则这一段就会被当成
	// 「短文件只有一段」而仓促定论，直接返回错误交由上层记本次检测失败。
	minOK := len(starts)
	if minOK > fakeQuorum {
		minOK = fakeQuorum
	}
	if len(segs) < minOK {
		return nil, fmt.Errorf("采样段解码不完整：成功 %d/%d 段（至少需要 %d 段）：%v",
			len(segs), len(starts), minOK, lastErr)
	}
	return segs, nil
}

// segmentStarts 给出抽段起点（秒）。取样区先扣掉首尾各 segStartMargin/
// segEndMargin，再在剩余区间等距铺开，所以第一段落在主体开头、最后一段
// 落在主体收尾：拼接/换源造成的台阶一定能被某一段盖到。
// 短歌放不下这么多段时就收窄段数，绝不让段与段重叠（同一段内容算三遍
// 会让「几段一致」失去意义）。
func segmentStarts(duration float64, count int) []float64 {
	lo, hi := segStartMargin, duration-segEndMargin-segSeconds
	if hi-lo < segSeconds*float64(count-1) || hi-lo < segSeconds {
		// 主体区塞不下这么多段（短歌）：退回全曲范围内铺开，再收窄段数。
		lo, hi = 0, duration-segSeconds
	}
	if hi < lo {
		return []float64{0}
	}
	if hi-lo < segSeconds*float64(count-1) {
		count = int((hi-lo)/segSeconds) + 1
	}
	if count <= 1 {
		return []float64{lo}
	}
	out := make([]float64, 0, count)
	for i := 0; i < count; i++ {
		st := lo + (hi-lo)*float64(i)/float64(count-1)
		if st < 0 {
			st = 0
		}
		out = append(out, st)
	}
	return out
}

// isDSDCodec 识别 DSD 系编码：DSF 报 dsd_lsbf/dsd_msbf，DFF 的压缩 DST
// 报 dst；两者都是 1-bit 高码率流，需要按 DSD 规则降采样分析。
func isDSDCodec(codec string) bool {
	c := strings.ToLower(strings.TrimSpace(codec))
	return strings.HasPrefix(c, "dsd") || c == "dst"
}

// rejectRate 判断是否按采样率上限拒绝：DSD 豁免（走 analysisRate 降采样），
// 普通 PCM 超过 maxPcmAnalysisRate 才视为伪造/损坏。
func rejectRate(p Params) bool {
	if isDSDCodec(p.Codec) {
		return false
	}
	return p.Rate > maxPcmAnalysisRate
}

// analysisRate 返回解码输出采样率，0 表示保持容器原生。
// 只有 DSD 需要降：原生 2.8MHz 起，8 秒两声道要 90MB，三路并发会把 NAS
// 内存打满；DSD 的音乐内容远低于 88.2k，降到 176.4k 不影响台阶判据。
// 其余格式必须保持原生——重采样会抹掉「44.1k 升到 48k」这条证据。
func analysisRate(p Params) int {
	if isDSDCodec(p.Codec) && p.Rate > dsdAnalysisRate {
		return dsdAnalysisRate
	}
	return 0
}

// effectiveRate 是判据实际看到的采样率（解码输出率，不是容器声明率）。
func effectiveRate(p Params) int {
	if r := analysisRate(p); r > 0 {
		return r
	}
	return p.Rate
}

// estimateSegmentBytes 估算单段分析内存峰值：s16 原始交错缓冲 4B/帧（立体声 2 声道
// × 2B），加两路 float64 分析数据 16B/帧（2 声道 × 8B），合计 20B/帧。
func estimateSegmentBytes(seconds float64, rate int) int64 {
	return int64(seconds*float64(rate)) * 20
}

// decodeSegment 把指定起点的一段解成两路 float64（-1..1），按 L、R 顺序返回。
// outRate > 0 时按该采样率输出，0 表示保持容器原生率。
//
// 固定输出两声道：单声道源会被复制成两路相同样本，多声道源交给 ffmpeg 默认
// 矩阵下混到立体声。不能在这里先混成单声道——左右反相的段落会被抵消成静音，
// 谱面上凭空出现一条断崖；同时单声道也丢掉了侧声道里的编码器痕迹。
func decodeSegment(ffmpegPath, file string, nativeRate, outRate int, start, seconds float64) (pcmChannels, error) {
	return decodeSegmentContext(context.Background(), ffmpegPath, file, nativeRate, outRate, start, seconds)
}

func decodeSegmentContext(ctx context.Context, ffmpegPath, file string, nativeRate, outRate int, start, seconds float64) (pcmChannels, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	rate := outRate
	if rate <= 0 {
		rate = nativeRate
	}
	// 内存上限兜底：按帧数估算 s16 原始缓冲（4B/帧）+ 两路 float64 分析数据
	// （16B/帧），合计 20B/帧，超限直接拒绝，不把整段读进内存。
	if estimated := estimateSegmentBytes(seconds, rate); estimated > maxSegmentAnalysisBytes {
		return nil, fmt.Errorf("采样率过高（%dHz），解码输出超出内存上限", rate)
	}
	args := []string{
		"-nostdin", "-hide_banner", "-v", "error",
		"-ss", strconv.FormatFloat(start, 'f', 3, 64),
		"-t", strconv.FormatFloat(seconds, 'f', 3, 64),
		"-i", file,
		"-map", "0:a:0", "-vn",
		"-ac", "2",
	}
	if outRate > 0 {
		args = append(args, "-ar", strconv.Itoa(outRate))
	}
	args = append(args, "-c:a", "pcm_s16le", "-f", "s16le", "pipe:1")
	maxPCMOut := int64(seconds*float64(rate))*4 + 64*1024
	out, err := avio.RunLimitContext(ctx, ffmpegPath, decodeTimeout, maxPCMOut, args...)
	// 非零退出说明解码中途失败/被截断；即使已经输出部分 PCM 也不能当成完整段
	// 下结论，否则损坏音频会被判成真无损或画出假频谱。
	if err != nil {
		return nil, fmt.Errorf("解码失败：%w", err)
	}
	n := len(out) / 4
	if n == 0 {
		return nil, fmt.Errorf("解码没有输出")
	}
	left := make([]float64, n)
	right := make([]float64, n)
	for i := 0; i < n; i++ {
		left[i] = float64(int16(binary.LittleEndian.Uint16(out[i*4:]))) / 32768    // #nosec G115 -- 有符号 PCM 解码，按补码回绕是预期行为
		right[i] = float64(int16(binary.LittleEndian.Uint16(out[i*4+2:]))) / 32768 // #nosec G115 -- 有符号 PCM 解码，按补码回绕是预期行为
	}
	return pcmChannels{left, right}, nil
}

// maxRMS 取所有声道里最大的 RMS。电平判据用它，语义是「这一段有没有内容」：
// 任一路有声就算有声，不能被另一路静音拉低。
func (c pcmChannels) maxRMS() float64 {
	best := 0.0
	for _, ch := range c {
		if r := rms(ch); r > best {
			best = r
		}
	}
	return best
}

// probeBitDepthAcrossSegments 逐段尝试位深检测：首段可能是静音/前奏，不能因
// 非零样本不足就放过整轨；跳过没有足够非零样本的段，遇到第一段能下结论的为止。
func probeBitDepthAcrossSegments(ffmpegPath, file string, bits int, starts []float64) (int, bool) {
	eff, padded, _ := probeBitDepthAcrossSegmentsContext(context.Background(), ffmpegPath, file, bits, starts)
	return eff, padded
}

func probeBitDepthAcrossSegmentsContext(ctx context.Context, ffmpegPath, file string, bits int, starts []float64) (int, bool, error) {
	for _, start := range starts {
		if err := ctx.Err(); err != nil {
			return bits, false, err
		}
		eff, padded, decided, err := probeBitDepthInfoContext(ctx, ffmpegPath, file, bits, start)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return bits, false, ctxErr
			}
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return bits, false, err
			}
			continue
		}
		if !decided {
			continue
		}
		if padded {
			return eff, true, nil
		}
		return bits, false, nil
	}
	return bits, false, nil
}

// probeBitDepth 用原生位深解一段出来，查低位是否恒零。
func probeBitDepth(ffmpegPath, file string, bits int, start float64) (int, bool, error) {
	eff, padded, _, err := probeBitDepthInfo(ffmpegPath, file, bits, start)
	return eff, padded, err
}

// probeBitDepthInfo 在 probeBitDepth 基础上返回 decided（这段样本量/非零占比是否足以判定）。
// ffmpeg 对 >16bit 的整数音频统一左对齐到 s32le 容器输出（20bit 时低 12 位是 0），
// 所以必须右移 32-bits 还原成右对齐的原生位深，再交给 CheckBitDepth 统计尾零。
func probeBitDepthInfo(ffmpegPath, file string, bits int, start float64) (int, bool, bool, error) {
	return probeBitDepthInfoContext(context.Background(), ffmpegPath, file, bits, start)
}

func probeBitDepthInfoContext(ctx context.Context, ffmpegPath, file string, bits int, start float64) (int, bool, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return 0, false, false, err
	}
	if bits > 32 {
		return bits, false, false, nil
	}
	codec, format := "pcm_s16le", "s16le"
	if bits > 16 {
		codec, format = "pcm_s32le", "s32le"
	}
	out, err := avio.RunContext(ctx, ffmpegPath, decodeTimeout,
		"-nostdin", "-hide_banner", "-v", "error",
		"-ss", strconv.FormatFloat(start, 'f', 3, 64),
		"-t", strconv.FormatFloat(bitDepthSeconds, 'f', 3, 64),
		"-i", file,
		"-map", "0:a:0", "-vn",
		"-c:a", codec, "-f", format, "pipe:1",
	)
	if err != nil {
		return 0, false, false, fmt.Errorf("位深解码失败：%w", err)
	}
	width := 16
	if bits > 16 {
		width = 32
	}
	samples := int32Samples(out, width)
	if len(samples) == 0 {
		return 0, false, false, fmt.Errorf("位深解码没有输出")
	}
	if bits > 16 {
		if shift := uint(32 - bits); shift > 0 {
			for i := range samples {
				samples[i] >>= shift
			}
		}
	}
	eff, padded, decided := checkBitDepth(samples, bits)
	return eff, padded, decided, nil
}

// int32Samples 把原生位深的交错 PCM 读成 int32（右对齐）。
func int32Samples(buf []byte, bits int) []int32 {
	var width int
	switch {
	case bits <= 16:
		width = 2
	case bits <= 24:
		width = 3
	default:
		width = 4
	}
	n := len(buf) / width
	out := make([]int32, 0, n)
	for i := 0; i < n; i++ {
		b := buf[i*width : i*width+width]
		switch width {
		case 2:
			out = append(out, int32(int16(binary.LittleEndian.Uint16(b)))) // #nosec G115 -- 16-bit 有符号 PCM 符号扩展
		case 3:
			v := int32(b[0]) | int32(b[1])<<8 | int32(b[2])<<16
			if v&0x800000 != 0 {
				v |= ^0xFFFFFF // 符号扩展
			}
			out = append(out, v)
		default:
			out = append(out, int32(binary.LittleEndian.Uint32(b))) // #nosec G115 -- 32-bit 有符号 PCM 按补码读取
		}
	}
	return out
}

// BandTable 返回 17-22kHz 每 500Hz 的平均电平（dB，相对满量程），
// 取中间一段算。这是调阈值的辅助：SpectrumCliff 只有 20dB 时到底是不是
// 「内容真的没了」，靠这张表判断。
func BandTable(ffmpegPath, ffprobePath, file string) ([]float64, int) {
	p, err := ProbeParams(ffprobePath, file)
	if err != nil || p.Rate <= 0 || p.Duration <= 0 {
		return nil, 0
	}
	starts := segmentStarts(p.Duration, segCount)
	effRate := effectiveRate(p)
	chs, err := decodeSegment(ffmpegPath, file, p.Rate, analysisRate(p), starts[len(starts)/2], segSeconds)
	if err != nil {
		return nil, effRate
	}
	db := welchMixDB(chs, frameSize, hannWindow(frameSize))
	binHz := float64(effRate) / float64(frameSize)
	nyq := float64(effRate) / 2
	var out []float64
	// 17k-26k 覆盖 44.1k/48k 的台阶，也够看到 96k 容器里 22.05k 之后到底空不空。
	for hz := 17000.0; hz < 26000 && hz+500 <= nyq; hz += 500 {
		out = append(out, bandMeanDB(db, binHz, hz, hz+500))
	}
	return out, effRate
}

// Spectrum 是给界面画图用的谱面：频率轴 + 电平，外加这一步的判定。
// 点数固定 512，端到端 JSON 只有几 KB，前端 canvas 直接按数组画。
type Spectrum struct {
	Rate      int       `json:"rate"`
	NyquistHz float64   `json:"nyquist_hz"`
	Freqs     []float64 `json:"freqs"`
	DB        []float64 `json:"db"`
	CutoffHz  float64   `json:"cutoff_hz"`
	Level     string    `json:"level"`
	Channel   string    `json:"channel"`
	Reasons   []string  `json:"reasons"`
	Segment   int       `json:"segment"`
	Segments  int       `json:"segments"`
	StartS    float64   `json:"start_s"`
}

// spectrumBins 是谱面曲线的点数。512 点在 1000px 宽的 canvas 上已经看不出锯齿，
// 再密只是让 JSON 变大。
const spectrumBins = 512

// SpectrumAt 解一段音频算谱面。segIndex 超出范围会自动夹到有效段，
// 让前端「上一个/下一个采样段」按钮不用先问后端有几段。
func SpectrumAt(ffmpegPath, ffprobePath, file string, segIndex int) (Spectrum, error) {
	p, err := ProbeParams(ffprobePath, file)
	if err != nil {
		return Spectrum{}, err
	}
	if p.Rate <= 0 || p.Duration <= 0 {
		return Spectrum{}, fmt.Errorf("容器没有可用的采样率/时长")
	}
	starts := segmentStarts(p.Duration, segCount)
	effRate := effectiveRate(p)
	out := Spectrum{Rate: effRate, NyquistHz: float64(effRate) / 2, Segments: len(starts), CutoffHz: -1}
	if segIndex < 0 || segIndex >= len(starts) {
		segIndex = len(starts) / 2
	}
	out.Segment = segIndex
	out.StartS = starts[segIndex]

	chs, err := decodeSegment(ffmpegPath, file, p.Rate, analysisRate(p), starts[segIndex], segSeconds)
	if err != nil {
		return out, err
	}
	db := welchMixDB(chs, frameSize, hannWindow(frameSize))
	binHz := float64(effRate) / float64(frameSize)
	out.Freqs, out.DB = downsampleSpectrum(db, binHz, float64(effRate)/2, spectrumBins)

	v := analyzeChannels(chs, effRate)
	out.CutoffHz = core.Round1NonNeg(v.CutoffHz)
	out.Level = v.Level
	out.Channel = v.Channel
	out.Reasons = v.Reasons
	return out, nil
}

// downsampleSpectrum 把 welchDB 的细粒度谱面按等宽频段聚合成 bins 个点。
// 用均值而不是取峰值：曲线是给人看趋势的，峰值保留会让单帧尖刺显得更抖。
func downsampleSpectrum(db []float64, binHz, nyq float64, bins int) ([]float64, []float64) {
	if bins <= 0 {
		return nil, nil
	}
	freqs := make([]float64, bins)
	vals := make([]float64, bins)
	total := nyq / float64(bins)
	for i := 0; i < bins; i++ {
		lo, hi := float64(i)*total, float64(i+1)*total
		freqs[i] = math.Round(lo*10) / 10
		// 电平是负数（dB 相对满量程），这里不能用 round1——它把负数当成
		// 「未检出」的哨兵值折叠成 -1。
		vals[i] = math.Round(bandMeanDB(db, binHz, lo, hi)*10) / 10
	}
	return freqs, vals
}

func atoiSafe(s string) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return 0
	}
	return n
}

func atofSafe(s string) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0
	}
	return f
}
