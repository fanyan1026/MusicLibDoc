package lossless

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/avio"
)

func TestProbeBitDepthSkipsSilentFirstSegment(t *testing.T) {
	t.Setenv("MLD_LOSSLESS_FAKE_BITDEPTH", "1")
	eff, padded := probeBitDepthAcrossSegments(os.Args[0], "in.flac", 24, []float64{0, 8})
	if !padded || eff != 16 {
		t.Fatalf("首段静音时应收敛到第二段判定位深注水：eff=%d padded=%v", eff, padded)
	}
}

func TestProbeBitDepthNative20BitNotPadded(t *testing.T) {
	ff := avio.FindFFmpeg()
	if ff == "" {
		t.Skip("ffmpeg 不可用，跳过原生 20bit 回归")
	}
	path := filepath.Join(t.TempDir(), "20bit.flac")
	writeFLAC20Constant(t, path, 11, 1)
	eff, padded, err := probeBitDepth(ff, path, 20, 0)
	if err != nil {
		t.Fatalf("probeBitDepth: %v", err)
	}
	if padded || eff != 20 {
		t.Fatalf("原生 20bit 不应判为位深注水：eff=%d padded=%v", eff, padded)
	}
}

func flacCRC8(data []byte) byte {
	var crc byte
	for _, b := range data {
		crc ^= b
		for i := 0; i < 8; i++ {
			if crc&0x80 != 0 {
				crc = (crc << 1) ^ 0x07
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

func flacCRC16(data []byte) uint16 {
	var crc uint16
	for _, b := range data {
		crc ^= uint16(b) << 8
		for i := 0; i < 8; i++ {
			if crc&0x8000 != 0 {
				crc = (crc << 1) ^ 0x8005
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

// writeFLAC20Constant 写一个最小原生 20bit FLAC：mono/44.1kHz/192 样点/帧，常量样本值。
func writeFLAC20Constant(t *testing.T, path string, frames int, value uint32) {
	t.Helper()
	const frameSamples = 192
	total := frames * frameSamples
	var si [34]byte
	binary.BigEndian.PutUint16(si[0:2], frameSamples)
	binary.BigEndian.PutUint16(si[2:4], frameSamples)
	si[6], si[9] = 12, 12 // min/max frame size 各 12 字节（24bit 字段低位在末字节）
	packed := (uint64(44100) << 44) | (uint64(19) << 36) | uint64(total)
	binary.BigEndian.PutUint64(si[10:18], packed)

	out := []byte{'f', 'L', 'a', 'C', 0x80, 0, 0, 34}
	out = append(out, si[:]...)
	for n := 0; n < frames; n++ {
		frame := []byte{0xFF, 0xF8, 0x19, 0x0A, byte(n)}
		frame = append(frame, flacCRC8(frame))
		frame = append(frame,
			0x00,
			byte((value>>12)&0xFF),
			byte((value>>4)&0xFF),
			byte((value&0xF)<<4),
		)
		crc := flacCRC16(frame)
		frame = append(frame, byte(crc>>8), byte(crc))
		out = append(out, frame...)
	}
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
}
