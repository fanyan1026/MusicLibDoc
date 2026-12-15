package lossless

// 从文件到结论的那一层：ffprobe 读容器声明、ffmpeg 抽段解码成 PCM、
// 再交给 Analyze。这一层刻意不整首解码——全库扫描时整首解码 5 分钟的歌要
// 几十秒，抽 3 段各 8 秒就够看清高频形态。

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/avio"
)

const (
	// segSeconds/segCount 是抽段参数：3 段各 8 秒，覆盖开头后、正中、收尾前的
	// 高频形态。只抽一段会被「安静的段落」带偏。
	segSeconds = 8
	segCount   = 3

	// decodeTimeout 是单段解码上限。8 秒音频在 NAS 上是秒级，超时说明文件异常
	// 或者磁盘在掉盘，直接放弃这首而不是把任务挂住。
	decodeTimeout = 45 * time.Second

	// probeTimeout 是 ffprobe 读容器头的上限。
	probeTimeout = 20 * time.Second

	// bitDepthSeconds 是位深检测解码的时长。1 秒足够拿到几十万样本，
	// 尾零分布稳定；再长只是白花时间。
	bitDepthSeconds = 1.0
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
	out, err := avio.Run(ffprobePath, probeTimeout,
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
//
// 返回值里的 error 只表示「这次没做成」（ffprobe/ffmpeg 不可用、文件读不动），
// 判断结论本身永远通过 Verdict 返回，不要用 error 表达「判不出来」。
func Probe(ffmpegPath, ffprobePath, file string) (Verdict, error) {
	p, err := ProbeParams(ffprobePath, file)
	if err != nil {
		return Verdict{Level: LevelUnknown, CutoffHz: -1}, err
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

	starts := segmentStarts(p.Duration, segCount)
	bestRMS := -1.0
	analyzed := 0
	var lastErr error
	for _, st := range starts {
		samples, err := decodeSegment(ffmpegPath, file, p.Rate, st, segSeconds)
		if err != nil {
			lastErr = err
			continue
		}
		analyzed++
		// 选「内容最多」的那一段下结论：安静的段落高频本来就没有东西，
		// 拿它判会把真无损冤枉成有损。
		if r := rms(samples); r > bestRMS {
			bestRMS = r
			v = Analyze(samples, p.Rate)
			v.NyquistHz = float64(p.Rate) / 2
		}
	}
	if analyzed == 0 {
		return v, fmt.Errorf("三段都没解出来：%v", lastErr)
	}

	// 位深注水：只对 20bit 以上、且不是 DSD 的文件查。
	if p.Bits >= 20 && !strings.HasPrefix(p.Codec, "dsd") {
		if eff, padded, err := probeBitDepth(ffmpegPath, file, p.Bits, starts[0]); err == nil && padded {
			v.Reasons = append(v.Reasons, ReasonBitDepthPadded)
			if v.Level == LevelOK || v.Level == LevelSuspect {
				v.Level = LevelUpsampled
			}
			v.EffectiveBits = eff
		}
	}
	return v, nil
}

// segmentStarts 给出抽段起点（秒）。不足两段长度的短歌只抽一段，
// 否则三段会彼此重叠、同一段内容被算三遍。
func segmentStarts(duration float64, count int) []float64 {
	if max := int(duration / float64(segSeconds)); max < count {
		// 不够抽满 count 段时按容量收窄；12 秒的短歌只会剩 1 段。
		count = max
	}
	if count <= 1 || duration <= segSeconds*2 {
		return []float64{0}
	}
	out := make([]float64, 0, count)
	for i := 1; i <= count; i++ {
		st := duration*float64(i)/float64(count+1) - segSeconds/2
		if st < 0 {
			st = 0
		}
		if st+segSeconds > duration {
			st = math.Max(0, duration-segSeconds)
		}
		out = append(out, st)
	}
	return out
}

// decodeSegment 把指定起点的一段解成单声道 float64（-1..1）。
// 采样率保持文件原生值：重采样会抹掉「44.1k 升到 48k」这条证据。
func decodeSegment(ffmpegPath, file string, rate int, start, seconds float64) ([]float64, error) {
	out, err := avio.Run(ffmpegPath, decodeTimeout,
		"-nostdin", "-hide_banner", "-v", "error",
		"-ss", strconv.FormatFloat(start, 'f', 3, 64),
		"-t", strconv.FormatFloat(seconds, 'f', 3, 64),
		"-i", file,
		"-map", "0:a:0", "-vn",
		"-ac", "1",
		"-c:a", "pcm_s16le", "-f", "s16le", "pipe:1",
	)
	if err != nil && len(out) == 0 {
		return nil, fmt.Errorf("解码失败：%w", err)
	}
	n := len(out) / 2
	if n == 0 {
		return nil, fmt.Errorf("解码没有输出")
	}
	samples := make([]float64, n)
	for i := 0; i < n; i++ {
		samples[i] = float64(int16(binary.LittleEndian.Uint16(out[i*2:]))) / 32768
	}
	return samples, nil
}

// probeBitDepth 用原生位深解一段出来，查低位是否恒零。
func probeBitDepth(ffmpegPath, file string, bits int, start float64) (int, bool, error) {
	codec, format := "pcm_s16le", "s16le"
	switch {
	case bits <= 16:
		codec, format = "pcm_s16le", "s16le"
	case bits <= 24:
		codec, format = "pcm_s24le", "s24le"
	default:
		codec, format = "pcm_s32le", "s32le"
	}
	out, err := avio.Run(ffmpegPath, decodeTimeout,
		"-nostdin", "-hide_banner", "-v", "error",
		"-ss", strconv.FormatFloat(start, 'f', 3, 64),
		"-t", strconv.FormatFloat(bitDepthSeconds, 'f', 3, 64),
		"-i", file,
		"-map", "0:a:0", "-vn",
		"-c:a", codec, "-f", format, "pipe:1",
	)
	if err != nil && len(out) == 0 {
		return 0, false, fmt.Errorf("位深解码失败：%w", err)
	}
	samples := int32Samples(out, bits)
	if len(samples) == 0 {
		return 0, false, fmt.Errorf("位深解码没有输出")
	}
	eff, padded := CheckBitDepth(samples, bits)
	return eff, padded, nil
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
			out = append(out, int32(int16(binary.LittleEndian.Uint16(b))))
		case 3:
			v := int32(b[0]) | int32(b[1])<<8 | int32(b[2])<<16
			if v&0x800000 != 0 {
				v |= ^0xFFFFFF // 符号扩展
			}
			out = append(out, v)
		default:
			out = append(out, int32(binary.LittleEndian.Uint32(b)))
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
	samples, err := decodeSegment(ffmpegPath, file, p.Rate, starts[len(starts)/2], segSeconds)
	if err != nil {
		return nil, p.Rate
	}
	db := welchDB(samples, frameSize, hannWindow(frameSize))
	binHz := float64(p.Rate) / float64(frameSize)
	nyq := float64(p.Rate) / 2
	var out []float64
	// 17k-26k 覆盖 44.1k/48k 的台阶，也够看到 96k 容器里 22.05k 之后到底空不空。
	for hz := 17000.0; hz < 26000 && hz+500 <= nyq; hz += 500 {
		out = append(out, bandMeanDB(db, binHz, hz, hz+500))
	}
	return out, p.Rate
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
	out := Spectrum{Rate: p.Rate, NyquistHz: float64(p.Rate) / 2, Segments: len(starts), CutoffHz: -1}
	if segIndex < 0 || segIndex >= len(starts) {
		segIndex = len(starts) / 2
	}
	out.Segment = segIndex
	out.StartS = starts[segIndex]

	samples, err := decodeSegment(ffmpegPath, file, p.Rate, starts[segIndex], segSeconds)
	if err != nil {
		return out, err
	}
	db := welchDB(samples, frameSize, hannWindow(frameSize))
	binHz := float64(p.Rate) / float64(frameSize)
	out.Freqs, out.DB = downsampleSpectrum(db, binHz, float64(p.Rate)/2, spectrumBins)

	v := Analyze(samples, p.Rate)
	out.CutoffHz = round1(v.CutoffHz)
	out.Level = v.Level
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

func round1(f float64) float64 {
	if f < 0 {
		return -1
	}
	return math.Round(f*10) / 10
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
