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

// writeWAV16Stereo 写双声道 16bit PCM WAV，左右声道样本分别给。
func writeWAV16Stereo(t *testing.T, path string, rate int, left, right []float64) {
	t.Helper()
	n := len(left)
	if len(right) < n {
		n = len(right)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("建不了测试文件：%v", err)
	}
	defer f.Close()
	dataBytes := n * 4
	hdr := make([]byte, 44)
	copy(hdr[0:], "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:], uint32(36+dataBytes))
	copy(hdr[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(hdr[16:], 16)
	binary.LittleEndian.PutUint16(hdr[20:], 1) // PCM
	binary.LittleEndian.PutUint16(hdr[22:], 2) // 立体声
	binary.LittleEndian.PutUint32(hdr[24:], uint32(rate))
	binary.LittleEndian.PutUint32(hdr[28:], uint32(rate*4))
	binary.LittleEndian.PutUint16(hdr[32:], 4)
	binary.LittleEndian.PutUint16(hdr[34:], 16)
	copy(hdr[36:], "data")
	binary.LittleEndian.PutUint32(hdr[40:], uint32(dataBytes))
	if _, err := f.Write(hdr); err != nil {
		t.Fatalf("写头失败：%v", err)
	}
	buf := make([]byte, dataBytes)
	for i := 0; i < n; i++ {
		binary.LittleEndian.PutUint16(buf[i*4:], uint16(int16(math.Round(left[i]*32767))))
		binary.LittleEndian.PutUint16(buf[i*4+2:], uint16(int16(math.Round(right[i]*32767))))
	}
	if _, err := f.Write(buf); err != nil {
		t.Fatalf("写数据失败：%v", err)
	}
}

// 左右反相的满带宽素材：下混成单声道会抵消成静音（旧实现会判 unknown），
// 分声道判之后应该看到正常的满带宽频谱，结论是 ok。
func TestProbeInvertedStereoIsNotFake(t *testing.T) {
	ff := avio.FindFFmpeg()
	fp := avio.FindFFprobe()
	if ff == "" || fp == "" {
		t.Skip("本机没有 ffmpeg/ffprobe")
	}
	const n = 1 << 19
	dir := t.TempDir()
	path := filepath.Join(dir, "inverted.wav")
	sig := shapedNoise(n, 44100, 71, brickwall(22000))
	inv := make([]float64, len(sig))
	for i, v := range sig {
		inv[i] = -v
	}
	writeWAV16Stereo(t, path, 44100, sig, inv)
	v, err := Probe(ff, fp, path)
	if err != nil {
		t.Fatalf("探测失败：%v", err)
	}
	if v.Level != LevelOK {
		t.Fatalf("反相立体声不应被判坏，实际 %s（cutoff=%.0f cliff=%.1f reasons=%v）",
			v.Level, v.CutoffHz, v.CliffDB, v.Reasons)
	}
}

// DSD 必须降到 176.4k 再判，其余格式保持原生采样率不动。
func TestAnalysisRate(t *testing.T) {
	if got := analysisRate(Params{Codec: "dsd_lsbf", Rate: 2822400}); got != dsdAnalysisRate {
		t.Fatalf("DSD 应降到 %d，实际 %d", dsdAnalysisRate, got)
	}
	if got := analysisRate(Params{Codec: "dst", Rate: 2822400}); got != dsdAnalysisRate {
		t.Fatalf("DST 应跟 DSD 一样降到 %d，实际 %d", dsdAnalysisRate, got)
	}
	if got := analysisRate(Params{Codec: "flac", Rate: 96000}); got != 0 {
		t.Fatalf("PCM 不应重采样，实际要求 %d", got)
	}
	if got := effectiveRate(Params{Codec: "dsd_lsbf", Rate: 2822400}); got != dsdAnalysisRate {
		t.Fatalf("DSD 的有效采样率应为 %d，实际 %d", dsdAnalysisRate, got)
	}
	if got := effectiveRate(Params{Codec: "flac", Rate: 44100}); got != 44100 {
		t.Fatalf("PCM 的有效采样率应为原生值，实际 %d", got)
	}
}

// 采样率上限：DSD 豁免；普通 PCM 超过 maxPcmAnalysisRate 才拒绝，阈值与单段
// 内存上限口径一致（384k/352.8k 在范围内，768k 超出内存与采样率双上限）。
func TestRejectRate(t *testing.T) {
	cases := []struct {
		name  string
		codec string
		rate  int
		want  bool
	}{
		{"DSD64 豁免", "dsd_lsbf", 2822400, false},
		{"DSD128 豁免", "dsd128", 5644800, false},
		{"DST 压缩流豁免", "dst", 2822400, false},
		{"大写 DST 豁免", "DST", 2822400, false},
		{"384k PCM 放行", "flac", 384000, false},
		{"352.8k PCM 放行", "flac", 352800, false},
		{"44.1k PCM 放行", "flac", 44100, false},
		{"768k PCM 拒绝", "pcm_s16le", 768000, true},
		{"2MHz PCM 拒绝", "flac", 2000000, true},
	}
	for _, c := range cases {
		if got := rejectRate(Params{Codec: c.codec, Rate: c.rate}); got != c.want {
			t.Errorf("%s：rejectRate = %v，期望 %v", c.name, got, c.want)
		}
	}
}

// 单段内存估算必须覆盖原始 s16 缓冲 + 两路 float64 分析数据（20B/帧），
// 不能只按 s16 字节算；超高采样率段在低内存 NAS 上才不会 OOM。
func TestEstimateSegmentBytes(t *testing.T) {
	cases := []struct {
		name    string
		rate    int
		seconds float64
		within  bool
	}{
		{"44.1k 8s 远低于上限", 44100, 8, true},
		{"384k 8s 仍在上限内", 384000, 8, true},
		{"600k 8s 与采样率阈值对齐、在上限内", 600000, 8, true},
		{"DSD 降到 176.4k 8s 在上限内", 176400, 8, true},
		{"768k 8s 超内存上限", 768000, 8, false},
	}
	for _, c := range cases {
		got := estimateSegmentBytes(c.seconds, c.rate)
		within := got <= maxSegmentAnalysisBytes
		if within != c.within {
			t.Errorf("%s：估算 %d 字节，在上限内=%v，期望 %v", c.name, got, within, c.within)
		}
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
