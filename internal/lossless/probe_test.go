package lossless

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/avio"
)

// writeWAV16 写一个单声道 16bit PCM WAV。探针只认容器与 PCM，WAV 是最省事的
// 真实文件：不用编码器，也不会有 FLAC 编码器版本差异。
func writeWAV16(t *testing.T, path string, rate int, samples []float64) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("建不了测试文件：%v", err)
	}
	defer f.Close()
	dataBytes := len(samples) * 2
	hdr := make([]byte, 44)
	copy(hdr[0:], "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:], uint32(36+dataBytes))
	copy(hdr[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(hdr[16:], 16)
	binary.LittleEndian.PutUint16(hdr[20:], 1) // PCM
	binary.LittleEndian.PutUint16(hdr[22:], 1) // 单声道
	binary.LittleEndian.PutUint32(hdr[24:], uint32(rate))
	binary.LittleEndian.PutUint32(hdr[28:], uint32(rate*2))
	binary.LittleEndian.PutUint16(hdr[32:], 2)
	binary.LittleEndian.PutUint16(hdr[34:], 16)
	copy(hdr[36:], "data")
	binary.LittleEndian.PutUint32(hdr[40:], uint32(dataBytes))
	if _, err := f.Write(hdr); err != nil {
		t.Fatalf("写头失败：%v", err)
	}
	buf := make([]byte, len(samples)*2)
	for i, v := range samples {
		s := int16(math.Round(v * 32767))
		binary.LittleEndian.PutUint16(buf[i*2:], uint16(s))
	}
	if _, err := f.Write(buf); err != nil {
		t.Fatalf("写数据失败：%v", err)
	}
}

// TestProbeEndToEnd 用真实 WAV 走一遍 ffprobe → ffmpeg 抽段 → 判据。
// 合成噪声的谱形是已知的，所以结论可以钉死；没有 ffmpeg 的环境直接跳过。
func TestProbeEndToEnd(t *testing.T) {
	ff := avio.FindFFmpeg()
	fp := avio.FindFFprobe()
	if ff == "" || fp == "" {
		t.Skip("本机没有 ffmpeg/ffprobe")
	}
	// 2^19 样本 ≈ 11.9 秒 @44.1k、10.9 秒 @48k，够 3 段各 8 秒的抽段。
	const n = 1 << 19
	cases := []struct {
		name string
		rate int
		cut  float64
		want string
	}{
		{"fake44.wav", 44100, 18000, LevelFake},
		{"ok44.wav", 44100, 22000, LevelOK},
		{"upsampled48.wav", 48000, 22000, LevelUpsampled},
	}
	dir := t.TempDir()
	for i, c := range cases {
		path := filepath.Join(dir, c.name)
		writeWAV16(t, path, c.rate, shapedNoise(n, c.rate, uint64(31+i), brickwall(c.cut)))
		v, err := Probe(ff, fp, path)
		if err != nil {
			t.Fatalf("%s：探测失败：%v", c.name, err)
		}
		if v.Level != c.want {
			t.Fatalf("%s 应判 %s，实际 %s（cutoff=%.0f cliff=%.1f hf=%.1f reasons=%v）",
				c.name, c.want, v.Level, v.CutoffHz, v.CliffDB, v.HFAttenuationDB, v.Reasons)
		}
	}
}

func TestSpectrumAtShape(t *testing.T) {
	ff := avio.FindFFmpeg()
	fp := avio.FindFFprobe()
	if ff == "" || fp == "" {
		t.Skip("本机没有 ffmpeg/ffprobe")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "curve.wav")
	const n = 1 << 19
	writeWAV16(t, path, 44100, shapedNoise(n, 44100, 41, brickwall(18000)))

	sp, err := SpectrumAt(ff, fp, path, 1)
	if err != nil {
		t.Fatalf("算谱面失败：%v", err)
	}
	if len(sp.Freqs) != spectrumBins || len(sp.DB) != spectrumBins {
		t.Fatalf("曲线点数 = %d/%d，期望 %d", len(sp.Freqs), len(sp.DB), spectrumBins)
	}
	// 频率轴必须单调递增，否则前端画线会折回去。
	for i := 1; i < len(sp.Freqs); i++ {
		if sp.Freqs[i] <= sp.Freqs[i-1] {
			t.Fatalf("频率轴不单调：%v", sp.Freqs[i-1:i+1])
		}
	}
	// 18k 硬截止的样本：低频段应明显高于 20k 以上。
	if sp.DB[20] <= sp.DB[len(sp.DB)-1] {
		t.Fatalf("低频段没有高于顶部：low=%.1f top=%.1f", sp.DB[20], sp.DB[len(sp.DB)-1])
	}
	if sp.Level != LevelFake || sp.CutoffHz <= 0 {
		t.Fatalf("18k 截止应判 fake 且带截止值，实际 %s cutoff=%.0f", sp.Level, sp.CutoffHz)
	}
	// 越界段号要自动夹到中间段，而不是报错。
	sp2, err := SpectrumAt(ff, fp, path, 99)
	if err != nil {
		t.Fatalf("越界段号应自动夹取：%v", err)
	}
	if sp2.Segment != sp2.Segments/2 {
		t.Fatalf("越界段号应落在中间段，实际 %d/%d", sp2.Segment, sp2.Segments)
	}
}

func TestSegmentStartsCoversSong(t *testing.T) {
	// 5 分钟的歌：三段应落在 0:57、2:30、4:00 附近，且都不越界。
	starts := segmentStarts(300, 3)
	if len(starts) != 3 {
		t.Fatalf("应抽 3 段，实际 %d", len(starts))
	}
	for i, st := range starts {
		if st < 0 || st+segSeconds > 300 {
			t.Fatalf("第 %d 段越界：%v", i, st)
		}
	}
	// 12 秒的歌不足两段，只抽一段，避免同一段内容被算三遍。
	if got := segmentStarts(12, 3); len(got) != 1 || got[0] != 0 {
		t.Fatalf("短歌应只抽一段，实际 %v", got)
	}
	// 30 秒的歌够三段，三段的起点必须都在范围内。
	short := segmentStarts(30, 3)
	if len(short) != 3 {
		t.Fatalf("30 秒的歌应抽 3 段，实际 %v", short)
	}
	for i, st := range short {
		if st < 0 || st+segSeconds > 30 {
			t.Fatalf("第 %d 段越界：%v", i, st)
		}
	}
}
