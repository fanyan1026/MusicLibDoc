package media

// MP3 容器校验：只认 ID3 不够，音频区必须能定位到合法 MPEG Layer III 帧，
// 防止 FLAC/M4A/损坏文件改成 .mp3 后缀后仍被当空标签文件写入。

import (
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
	}
	return false
}

func validateMP3Audio(f *os.File, audioStart, end int64) error {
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
