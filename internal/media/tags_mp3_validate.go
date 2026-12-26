package media

// MP3 容器校验：只认 ID3 不够，音频区必须能定位到合法 MPEG Layer III 帧，
// 防止 FLAC/M4A/损坏文件改成 .mp3 后缀后仍被当空标签文件写入。

import (
	"encoding/binary"
	"errors"
	"io"
	"os"
)

// errWrongContainer 表示扩展名是 .mp3，但音频区完全找不到合法 MPEG 帧头，
// 多半是 FLAC/M4A/损坏文件改后缀；继续当空标签 MP3 写入会污染原容器。
var errWrongContainer = errors.New("不是合法的 MP3 音频（未找到 MPEG 帧头）")

// maxMP3FrameProbe 只读音频区前 64 KiB 找帧同步，避免大文件整首预读。
const maxMP3FrameProbe = 64 << 10

func hasMPEGFrameSync(buf []byte) bool {
	for i := 0; i+3 < len(buf); i++ {
		if buf[i] != 0xFF {
			continue
		}
		b1 := buf[i+1]
		if b1 == 0xFF || b1&0xE0 != 0xE0 {
			continue
		}
		if _, ok := parseMP3Frame(buf, i); ok {
			return true
		}
		if hasFreeFormatPair(buf, i) {
			return true
		}
	}
	return false
}

// hasFreeFormatPair 保守识别自由码率（bitrate index=0）MP3：帧头合法且
// 向后 4 KiB 内还能找到同版本/同采样率/同码率位的下一个帧头，避免随机字节误判。
func hasFreeFormatPair(buf []byte, i int) bool {
	if !isFreeFormatMPEGHeader(buf, i) {
		return false
	}
	for j := i + 24; j+3 < len(buf) && j-i <= 4096; j++ {
		if buf[j] != buf[i] || buf[j+1] != buf[i+1] || buf[j+3] != buf[i+3] {
			continue
		}
		// padding 位可能随帧变化，比较时忽略 bit1。
		if (buf[j+2] & 0xFD) == (buf[i+2] & 0xFD) {
			return true
		}
	}
	return false
}

func isFreeFormatMPEGHeader(buf []byte, i int) bool {
	if i+3 >= len(buf) || buf[i] != 0xFF {
		return false
	}
	b1, b2, b3 := buf[i+1], buf[i+2], buf[i+3]
	if b1&0xE0 != 0xE0 {
		return false
	}
	version := (b1 >> 3) & 0x03
	layer := (b1 >> 1) & 0x03
	if version == 1 || layer != 1 {
		return false
	}
	if b2>>4 != 0 || (b2>>1)&0x03 == 3 { // 自由码率；采样率不能是保留值
		return false
	}
	return b3&0x03 != 2 // emphasis 保留值
}

// mp3LeadingAPESkip 跳过音频区开头的 APEv2 标签（常见于带内嵌封面的文件）：
// 头 32 字节 + tag size（包含尾标，不含头）就是真正的音频起点。
func mp3LeadingAPESkip(f *os.File, start, end int64) int64 {
	if end-start < 32 {
		return start
	}
	var h [32]byte
	if _, err := f.ReadAt(h[:], start); err != nil {
		return start
	}
	if string(h[:8]) != "APETAGEX" {
		return start
	}
	size := int64(binary.LittleEndian.Uint32(h[12:16]))
	next := start + 32 + size
	if size <= 0 || next > end {
		return start
	}
	return next
}

// mp3AudioRange 跳过音频区开头的前置 APEv2 标签，返回调整后的起点与长度。
func mp3AudioRange(f *os.File, start, size int64) (int64, int64) {
	end := start + size
	s := mp3LeadingAPESkip(f, start, end)
	return s, end - s
}

func validateMP3Audio(f *os.File, audioStart, end int64) error {
	audioStart = mp3LeadingAPESkip(f, audioStart, end)
	if end-audioStart <= 0 {
		return errWrongContainer
	}
	n := end - audioStart
	if n > maxMP3FrameProbe {
		n = maxMP3FrameProbe
	}
	buf := make([]byte, n)
	if _, err := f.ReadAt(buf, audioStart); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if !hasMPEGFrameSync(buf) {
		return errWrongContainer
	}
	return nil
}
