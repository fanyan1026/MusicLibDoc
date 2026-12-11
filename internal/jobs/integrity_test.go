package jobs

import (
	"path/filepath"
	"strings"
	"testing"
)

// 显式配置的 ffmpeg 路径不存在时必须报错：自动入库会停下来提示用户，
// 而不是悄悄退化成「只按大小/时间判断」把半成品搬进库。
func TestResolveFFmpegRejectsBadPath(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-ffmpeg")
	if _, err := resolveFFmpeg(missing); err == nil {
		t.Fatal("不存在的 ffmpeg 路径应报错")
	} else if !strings.Contains(err.Error(), "ffmpeg") {
		t.Fatalf("错误信息应提到 ffmpeg：%v", err)
	}
}
