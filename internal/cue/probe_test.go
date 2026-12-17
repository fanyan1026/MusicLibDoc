package cue

import (
	"context"
	"testing"
)

func TestProbeDurationCtxAlreadyCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := ProbeDurationCtx(ctx, "不存在的文件.mp3"); got != 0 {
		t.Fatalf("已取消的 ctx 应立即返回 0，实际 %v", got)
	}
}

func TestParseFFmpegDuration(t *testing.T) {
	s := "  Duration: 00:04:12.50, start: 0.000000, bitrate: 320 kb/s\n"
	if got := parseFFmpegDuration(s); got < 252.4 || got > 252.6 {
		t.Fatalf("应解析为 252.5 秒，实际 %v", got)
	}
}
