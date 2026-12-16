package lossless

import (
	"encoding/binary"
	"math"
	"testing"
)

// 5kHz 正弦在 44.1k 下应该只点亮 5k 附近的几行，20k 行应该是黑的；
// 同时平均谱也该在 5k 附近出现峰值。
func TestSTFTPassKeepsBand(t *testing.T) {
	const rate = 44100
	n := rate * 2
	samples := make([]float64, n)
	for i := range samples {
		samples[i] = 0.5 * math.Sin(2*math.Pi*5000*float64(i)/rate)
	}
	const w, h = 64, 32
	hop := spectroHop(n, w)
	avg, data := stftPass(pcm16FromFloats(samples), rate, w, h, hop)
	if len(data) != w*h {
		t.Fatalf("长度应为 %d，实际 %d", w*h, len(data))
	}
	rowMean := func(row int) float64 {
		sum := 0.0
		for col := 0; col < w; col++ {
			sum += float64(data[row*w+col])
		}
		return sum / w
	}
	// 32 行铺满 22.05k，5k 落在第 7 行，20k 落在第 29 行。
	if got, want := rowMean(7), rowMean(29); got <= want {
		t.Fatalf("5kHz 行应更亮：5k=%v 20k=%v", got, want)
	}
	// 16bit 量化噪声底在 −96dBFS 量级，落到这一行大约是 8/255；旧实现用 float64
	// 精确正弦，20k 行接近 0。阈值放宽到 12 仍能区分「全黑」与「有信号」。
	if rowMean(29) > 12 {
		t.Fatalf("20kHz 行应接近全黑，实际 %v", rowMean(29))
	}
	if len(avg) != spectrogramFrame/2+1 {
		t.Fatalf("平均谱 bin 数不对：%d", len(avg))
	}
	// 平均谱的峰值应落在 5kHz（0.25 秒一帧，bin=21.5Hz，5000/21.5≈232）。
	peak := 0
	for k, v := range avg {
		if v > avg[peak] {
			peak = k
		}
	}
	if hz := float64(peak) * rate / spectrogramFrame; math.Abs(hz-5000) > 200 {
		t.Fatalf("峰值频率应在 5kHz 附近，实际 %.0fHz", hz)
	}
}

func TestSpectroHopClampsToHalfFrame(t *testing.T) {
	// 短音频（宽度很大）时不能退化成 1 样本一帧，至少保留半窗重叠。
	if hop := spectroHop(spectrogramFrame*2, 1000); hop < spectrogramFrame/2 {
		t.Fatalf("hop 应不小于 %d，实际 %d", spectrogramFrame/2, hop)
	}
	// 长音频按宽度摊开，帧数落在 width*2 附近。
	const n = 48000 * 60
	if hop := spectroHop(n, 900); n/hop < 900 || n/hop > 900*2+1 {
		t.Fatalf("60s 音频的帧数应接近 900*2，实际 %d", n/hop)
	}
}

// 左右反相的两条声道：时域下混会抵消成静音（整张图全黑），
// 按功率平均后 5kHz 行应该依然是亮的。
func TestSTFTPassKeepsInvertedStereo(t *testing.T) {
	const rate = 44100
	n := rate
	sig := make([]float64, n)
	inv := make([]float64, n)
	for i := 0; i < n; i++ {
		sig[i] = 0.5 * math.Sin(2*math.Pi*5000*float64(i)/rate)
		inv[i] = -sig[i]
	}
	const w, h = 32, 32
	hop := spectroHop(n, w)
	_, data := stftPass(pcm16FromFloats(sig, inv), rate, w, h, hop)
	rowMean := func(row int) float64 {
		sum := 0.0
		for col := 0; col < w; col++ {
			sum += float64(data[row*w+col])
		}
		return sum / w
	}
	if rowMean(7) <= rowMean(29)+30 {
		t.Fatalf("反相立体声的 5kHz 行应明显比 20kHz 行亮：5k=%v 20k=%v",
			rowMean(7), rowMean(29))
	}
}

// 短音频的帧数少于列数：最后一列也必须有数据，否则右侧是一整条黑带，
// 看起来像「最后几秒高频消失」。
func TestSTFTPassFillsWidth(t *testing.T) {
	const rate = 44100
	const n = 15000 // 约 0.34 秒，帧数远少于列数
	sig := make([]float64, n)
	for i := range sig {
		sig[i] = 0.5 * math.Sin(2*math.Pi*1000*float64(i)/rate)
	}
	const w, h = 64, 32
	hop := spectroHop(n, w)
	_, data := stftPass(pcm16FromFloats(sig), rate, w, h, hop)
	// 每一列都要有数据：帧数少于列数时一帧要铺满自己那一段列，
	// 否则会出现「一列有、一列黑」的栅栏，看着像掉帧。
	for col := 0; col < w; col++ {
		brightest := byte(0)
		for row := 0; row < h; row++ {
			if v := data[row*w+col]; v > brightest {
				brightest = v
			}
		}
		if brightest == 0 {
			t.Fatalf("第 %d 列全黑（hop=%d，帧数 %d）", col, hop, 1+(n-spectrogramFrame)/hop)
		}
	}
}

func TestDBByte(t *testing.T) {
	cases := []struct {
		db   float64
		want byte
	}{{-140, 0}, {-120, 0}, {-60, 128}, {0, 255}, {12, 255}}
	for _, c := range cases {
		if got := dbByte(c.db); got != c.want {
			t.Fatalf("dbByte(%v)=%d，期望 %d", c.db, got, c.want)
		}
	}
}

// pcm16FromFloats 把 float64 声道样本量化成交错 16bit PCM，
// 让测试构造出与 decodeWhole 完全相同的输入形态。
func pcm16FromFloats(chs ...[]float64) pcm16 {
	n := 0
	if len(chs) > 0 {
		n = len(chs[0])
	}
	buf := make([]byte, n*len(chs)*2)
	for i := 0; i < n; i++ {
		for c, ch := range chs {
			v := int16(math.Round(ch[i] * 32767))
			binary.LittleEndian.PutUint16(buf[(i*len(chs)+c)*2:], uint16(v))
		}
	}
	return pcm16{buf: buf, chs: len(chs)}
}
