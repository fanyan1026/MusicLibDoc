package lossless

// 全曲谱面：打开频谱弹窗时算一次，同时给出「全曲平均曲线」和「全曲时频谱」。
//
// 扫描（(*jobs.Manager).StartLossless）仍然走三段抽样：8 秒 × 3 段、取内容最多的一段判定，
// 结果入库。这里是手动查看，口径不同：整首逐帧，看的是「这首歌整体长什么样」，
// 因此需要一次解码、一遍 FFT 同时产出两种图，避免来回切页签重算。
// 结果不入库、不缓存：算完发给前端，弹窗关掉就没了。

import (
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/avio"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

const (
	// spectrogramFrame 与 FFmpeg 默认的 2048 点一致，Spek 那张图也是这个窗长。
	spectrogramFrame = 2048
	// spectrogramSeconds 是单次解码上限：10 分钟 48k 立体声约 115MB，
	// 更长的曲目只画前 10 分钟，避免把 NAS 内存顶满。
	spectrogramSeconds = 600
	// spectrogramMaxRate 是解码采样率上限。96k/192k 母带降到 48k 仍能看清
	// 22.05k 台阶，但内存和 FFT 次数都省一半以上。
	spectrogramMaxRate = 48000
	// spectrogramDecodeTimeout 是整首解码的上限，比抽段的 45 秒宽得多。
	spectrogramDecodeTimeout = 180 * time.Second
	// spectrogramDBFloor 是颜色映射下限，与曲线纵轴一致（-120dB 全黑）。
	spectrogramDBFloor = -120.0
)

// Full 是一次解码同时算出的两种图：
//   - Freqs/DB/CutoffHz 给「曲线」页签（全曲平均谱，512 点）；
//   - Data 给「时频谱」页签（width×height 字节，行优先，第 0 行是 0Hz）。
type Full struct {
	Rate      int       `json:"rate"`
	NyquistHz float64   `json:"nyquist_hz"`
	Seconds   float64   `json:"seconds"`
	Width     int       `json:"width"`
	Height    int       `json:"height"`
	Frame     int       `json:"frame"`
	Hop       int       `json:"hop"`
	Freqs     []float64 `json:"freqs"`
	DB        []float64 `json:"db"`
	CutoffHz  float64   `json:"cutoff_hz"`
	Data      []byte    `json:"-"`
}

// FullAt 解整首（最多 spectrogramSeconds 秒）并一次算出平均曲线与时频谱。
func FullAt(ffmpegPath, ffprobePath, file string, width, height, bins int) (Full, error) {
	return FullAtContext(context.Background(), ffmpegPath, ffprobePath, file, width, height, bins)
}

// FullAtContext 与 FullAt 相同，但 ffprobe/ffmpeg 解码与 STFT 计算都响应 ctx 取消，
// 客户端关掉频谱弹窗后会及时结束并释放串行槽位。
func FullAtContext(ctx context.Context, ffmpegPath, ffprobePath, file string, width, height, bins int) (Full, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return Full{}, err
	}
	p, err := ProbeParamsContext(ctx, ffprobePath, file)
	if err != nil {
		return Full{}, err
	}
	if p.Rate <= 0 || p.Duration <= 0 {
		return Full{}, fmt.Errorf("容器没有可用的采样率/时长")
	}
	rate := p.Rate
	if rate > spectrogramMaxRate {
		rate = spectrogramMaxRate
	}
	seconds := p.Duration
	if seconds > spectrogramSeconds {
		seconds = spectrogramSeconds
	}
	out := Full{
		Rate: rate, NyquistHz: float64(rate) / 2, Seconds: seconds,
		Width: maxInt(width, 64), Height: maxInt(height, 32), Frame: spectrogramFrame,
	}
	src, err := decodeWholeContext(ctx, ffmpegPath, file, rate, seconds)
	if err != nil {
		return out, err
	}
	if src.samples() < spectrogramFrame {
		return out, fmt.Errorf("时长过短，算不出谱面")
	}
	out.Hop = spectroHop(src.samples(), out.Width)
	avg, data, err := stftPassContext(ctx, src, rate, out.Width, out.Height, out.Hop)
	if err != nil {
		return out, err
	}
	out.Data = data
	binHz := float64(rate) / float64(spectrogramFrame)
	out.Freqs, out.DB = downsampleSpectrum(avg, binHz, out.NyquistHz, bins)
	out.CutoffHz = cutoffOnAverage(avg, binHz, out.NyquistHz)
	return out, nil
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// pcm16 是解码出来的交错 16bit PCM（L,R,L,R…），直接引用解码缓冲。
//
// 不转成 []float64：600 秒 48k 立体声转 float64 要 422MB，而 FFT 每帧只用
// 2048 点，转换只在帧内做一次。峰值内存因此与「时长 × 声道 × 2 字节」同阶，
// 不再翻四倍（实测从 728MB 降到 200MB 上下）。
type pcm16 struct {
	buf []byte
	chs int
}

func (p pcm16) channels() int { return p.chs }

// samples 返回每声道样本数。
func (p pcm16) samples() int {
	if p.chs <= 0 {
		return 0
	}
	return len(p.buf) / (2 * p.chs)
}

// fill 把声道 ch 从 start 起的 len(dst) 个样本转成 float64 填进 dst。
// 返回 false 表示越界（最后一帧可能不完整）。
func (p pcm16) fill(ch, start int, dst []float64) bool {
	if ch < 0 || ch >= p.chs {
		return false
	}
	step := p.chs * 2
	for i := range dst {
		off := (start+i)*step + ch*2
		if off+2 > len(p.buf) {
			return false
		}
		dst[i] = float64(int16(binary.LittleEndian.Uint16(p.buf[off:]))) / 32768 // #nosec G115 -- 16-bit 有符号 PCM 符号扩展
	}
	return true
}

// decodeWhole 把整首解成 16bit 交错 PCM，采样率按 rate 重采样（只降，不升）。
// 固定两声道：时域下混会让左右反相的段落互相抵消，整张图出现一条假的空洞。
func decodeWhole(ffmpegPath, file string, rate int, seconds float64) (pcm16, error) {
	return decodeWholeContext(context.Background(), ffmpegPath, file, rate, seconds)
}

func decodeWholeContext(ctx context.Context, ffmpegPath, file string, rate int, seconds float64) (pcm16, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if rate <= 0 {
		rate = spectrogramMaxRate
	}
	// 输出上限与预计 PCM 长度对齐（2 声道 16bit = 4B/帧），并留少量重采样余量。
	maxOut := int64(seconds*float64(rate))*4 + 64*1024
	out, err := avio.RunLimitContext(ctx, ffmpegPath, spectrogramDecodeTimeout, maxOut,
		"-nostdin", "-hide_banner", "-v", "error",
		"-t", strconv.FormatFloat(seconds, 'f', 3, 64),
		"-i", file,
		"-map", "0:a:0", "-vn",
		"-ac", "2",
		"-ar", strconv.Itoa(rate),
		"-c:a", "pcm_s16le", "-f", "s16le", "pipe:1",
	)
	if err != nil {
		return pcm16{}, fmt.Errorf("解码失败：%w", err)
	}
	if len(out) < 4 {
		return pcm16{}, fmt.Errorf("解码没有输出")
	}
	return pcm16{buf: out, chs: 2}, nil
}

// spectroHop 让帧数落在 width*2 附近：长曲目跳得更远，短曲目不浪费。
// 下限是半窗重叠，保证曲线不至于太粗糙。
func spectroHop(n, width int) int {
	hop := n / (width * 2)
	if hop < spectrogramFrame/2 {
		hop = spectrogramFrame / 2
	}
	return hop
}

// stftPass 一遍扫完所有帧，同时累计「全曲平均谱」和「时频谱每格功率」。
// 两件事共用一次 FFT，打开弹窗只付一次解码+分析的钱。
func stftPass(src pcm16, rate, width, height, hop int) ([]float64, []byte) {
	avg, data, _ := stftPassContext(context.Background(), src, rate, width, height, hop)
	return avg, data
}

func stftPassContext(ctx context.Context, src pcm16, rate, width, height, hop int) ([]float64, []byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	win := hannWindow(spectrogramFrame)
	binHz := float64(rate) / float64(spectrogramFrame)
	nyq := float64(rate) / 2
	frames := 1 + (src.samples()-spectrogramFrame)/hop
	avgAcc := make([]float64, spectrogramFrame/2+1)
	colAcc := make([]float64, width*height)
	colN := make([]int, width)
	powers := make([]float64, height)
	scratch := make([]float64, spectrogramFrame)
	for f := 0; f < frames; f++ {
		if f&15 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, nil, err
			}
		}
		db := framePowerMeanDB(src, f*hop, win, scratch)
		if db == nil {
			continue
		}
		for k, v := range db {
			// dB 先还原成线性功率再平均，否则「平均」会变成「取较大者」。
			avgAcc[k] += math.Pow(10, v/10)
		}
		for row := 0; row < height; row++ {
			lo := float64(row) * nyq / float64(height)
			hi := float64(row+1) * nyq / float64(height)
			powers[row] = math.Pow(10, bandMeanDB(db, binHz, lo, hi)/10)
		}
		// 帧数可能少于列数（短曲目 hop 有下限）：一帧覆盖自己那一段列，
		// 按 [f*width/frames, (f+1)*width/frames) 铺开。直接按帧序号点状落列
		// 会留下「一列有数据、下一列全黑」的栅栏，看着像掉帧。
		colLo := f * width / maxInt(frames, 1)
		colHi := (f + 1) * width / maxInt(frames, 1)
		if colHi <= colLo {
			colHi = colLo + 1
		}
		if colHi > width {
			colHi = width
		}
		for col := colLo; col < colHi; col++ {
			base := col * height
			for row, p := range powers {
				colAcc[base+row] += p
			}
			colN[col]++
		}
	}
	return avgToDB(avgAcc, frames), colBytes(colAcc, colN, width, height), nil
}

// framePowerMeanDB 把一帧的多条声道按功率平均成一条 dB 谱。
// 不在时域下混：反相段落会互相抵消；也不在 dB 域平均：那是「取较大者」。
// scratch 是复用的帧缓冲，避免每帧再申请 2048 长度。
func framePowerMeanDB(src pcm16, start int, win []float64, scratch []float64) []float64 {
	if src.channels() <= 0 || start+len(win) > src.samples() {
		return nil
	}
	acc := make([]float64, len(win)/2+1)
	got := 0
	for ch := 0; ch < src.channels(); ch++ {
		if !src.fill(ch, start, scratch) {
			continue
		}
		for k, v := range spectrumDB(scratch, win) {
			acc[k] += math.Pow(10, v/10)
		}
		got++
	}
	if got == 0 {
		return nil
	}
	out := make([]float64, len(acc))
	for k, v := range acc {
		out[k] = 10 * math.Log10(v/float64(got)+1e-12)
	}
	return out
}

// avgToDB 把累加的功率还原成 dB。
func avgToDB(acc []float64, frames int) []float64 {
	if frames < 1 {
		return nil
	}
	out := make([]float64, len(acc))
	for k, v := range acc {
		out[k] = 10 * math.Log10(v/float64(frames)+1e-12)
	}
	return out
}

// colBytes 把每列的线性功率压成 0..255：-120dB → 0（黑），0dB → 255（红）。
func colBytes(colAcc []float64, colN []int, width, height int) []byte {
	data := make([]byte, width*height)
	for col := 0; col < width; col++ {
		n := colN[col]
		for row := 0; row < height; row++ {
			i := col*height + row
			p := colAcc[i]
			if n > 1 {
				p /= float64(n)
			}
			data[row*width+col] = dbByte(10 * math.Log10(p+1e-12))
		}
	}
	return data
}

// cutoffOnAverage 用全曲平均谱数找断崖位置，只做标注、不参与判定。
// 阈值刻意保守：整曲平均会把「安静段落」的高频一起摊平，断崖容易被抹平，
// 所以宁可返回 -1（不画线），也不要画一条误导人的线。
func cutoffOnAverage(avg []float64, binHz, nyq float64) float64 {
	if len(avg) < 8 {
		return -1
	}
	edge, cliff := findEdge(smoothDB(avg, 3), binHz, nyq)
	if cliff < cliffMinDB || nyq-edge <= naturalEdgeHz {
		return -1
	}
	return core.Round1NonNeg(edge)
}

// dbByte 把 dB 映射成 0..255：-120dB → 0（黑），0dB → 255（红）。
func dbByte(db float64) byte {
	v := math.Round((db - spectrogramDBFloor) / -spectrogramDBFloor * 255)
	if v < 0 {
		v = 0
	}
	if v > 255 {
		v = 255
	}
	return byte(v)
}
