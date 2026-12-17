package cue

// CUE 整轨时长探测：ffprobe 优先，缺失时退回解析 ffmpeg 输出。

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/avio"
)

// probeTimeout 是单次时长探测的硬上限：SMB/NFS 卡死或异常媒体不能让任务
// 取消/30 分钟看门狗都终止不了探测阶段。
const probeTimeout = 30 * time.Second

// ProbeDuration 取整轨总时长（秒），兼容不关心取消的旧调用方。
func ProbeDuration(audioPath string) float64 {
	return ProbeDurationCtx(context.Background(), audioPath)
}

// ProbeDurationCtx 同 ProbeDuration，但响应 ctx 取消并带独立超时。
// ffprobe 不可用时退回解析 ffmpeg 的「Duration: 00:04:12.34」输出——
// 缺 ffprobe 的 NAS 上不至于整条链路失效。
func ProbeDurationCtx(ctx context.Context, audioPath string) float64 {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return 0
	}
	pctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	if p := avio.FindFFprobe(); p != "" {
		out, err := avio.Output(pctx, p, "-v", "error", "-show_entries", "format=duration",
			"-of", "default=nw=1:nk=1", audioPath) // #nosec G204 -- p 来自固定候选/LookPath，路径由调用方校验
		if err == nil {
			if v, e := strconv.ParseFloat(strings.TrimSpace(string(out)), 64); e == nil && v > 0 {
				return v
			}
		}
		if pctx.Err() != nil {
			return 0
		}
	}
	exe := FindFFmpeg()
	if exe == "" {
		return 0
	}
	out, _ := avio.CombinedOutput(pctx, exe, "-hide_banner", "-i", audioPath) // #nosec G204 -- 同上
	return parseFFmpegDuration(string(out))
}

func parseFFmpegDuration(out string) float64 {
	i := strings.Index(out, "Duration: ")
	if i < 0 {
		return 0
	}
	s := out[i+len("Duration: "):]
	if j := strings.IndexAny(s, ",\r\n"); j >= 0 {
		s = s[:j]
	}
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 3 {
		return 0
	}
	h, e1 := strconv.ParseFloat(parts[0], 64)
	m, e2 := strconv.ParseFloat(parts[1], 64)
	sec, e3 := strconv.ParseFloat(parts[2], 64)
	if e1 != nil || e2 != nil || e3 != nil {
		return 0
	}
	return h*3600 + m*60 + sec
}
