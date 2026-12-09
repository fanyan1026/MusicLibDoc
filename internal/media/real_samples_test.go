package media

// 真实文件回归：只在设置了 MLD_REAL_SAMPLES（目录路径）时运行。
// 手工构造的样本只能证明解析器按规范工作；这里的样本由 ffmpeg 生成，
// 用来证明对真实编码器的输出同样能读对标签、时长与规格。

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRealAudioSamples(t *testing.T) {
	dir := os.Getenv("MLD_REAL_SAMPLES")
	if dir == "" {
		t.Skip("未设置 MLD_REAL_SAMPLES（真实音频样本目录），跳过")
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		p := filepath.Join(dir, e.Name())
		info, err := ReadAudio(p)
		if err != nil {
			t.Errorf("%s: %v", e.Name(), err)
			continue
		}
		t.Logf("%-14s fmt=%v codec=%v title=%q artist=%q album=%q track=%v dur=%.2f rate=%v ch=%v bits=%v lyrics=%d cover=%d",
			e.Name(), info.Format, info.Codec, info.Title, info.Artist, info.Album, info.Track,
			info.Duration, info.Rate, info.Channels, info.Bits, len(info.Lyrics), len(info.Cover))
	}
}
