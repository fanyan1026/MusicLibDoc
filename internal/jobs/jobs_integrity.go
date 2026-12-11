package jobs

// 自动入库前的音频完整性校验：调用系统 ffmpeg 把整首音频解码一遍，
// 半成品/截断文件会在解码中途报错，从而留在待整理目录，不会被搬进库。
//
// 为什么用 ffmpeg：项目本身只解析标签，不做音频解码；而飞牛等 NAS 系统
// 普遍内置 ffmpeg。纯 Go 解码覆盖不了 APE/WMA/DSF 这些格式，硬加依赖会
// 让包体变大且仍不全。

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// integrityDecodeTimeout 是单首完整解码的上限。按 20 倍实时解码估算，
// 3 小时的现场录音也能在 10 分钟内解完；超时视为未通过，文件原地保留。
const integrityDecodeTimeout = 15 * time.Minute

// resolveFFmpeg 决定用哪个 ffmpeg：
// 1. 用户在设置里显式填写的路径；
// 2. PATH 里的 ffmpeg；
// 3. 飞牛/常见 NAS 的固定位置。
func resolveFFmpeg(configured string) (string, error) {
	if p := strings.TrimSpace(configured); p != "" {
		if _, err := exec.LookPath(p); err != nil {
			return "", fmt.Errorf("设置里的 ffmpeg 路径不可用：%s", p)
		}
		return p, nil
	}
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		return p, nil
	}
	for _, p := range []string{
		"/usr/bin/ffmpeg",
		"/usr/local/bin/ffmpeg",
		"/usr/trim/bin/ffmpeg",
		"/usr/trim/ffmpeg",
	} {
		if _, err := exec.LookPath(p); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("找不到 ffmpeg（可在设置里填写完整路径）")
}

// verifyAudioIntegrity 完整解码音频。退出码非 0（含解码错误、文件截断、
// 超时）都算不完整；只把 stderr 前一段带回去，避免日志被 ffmpeg 刷屏。
func verifyAudioIntegrity(ffmpegPath, file string) error {
	if strings.TrimSpace(ffmpegPath) == "" {
		return fmt.Errorf("未指定 ffmpeg")
	}
	ctx, cancel := context.WithTimeout(context.Background(), integrityDecodeTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, ffmpegPath,
		"-nostdin",
		"-hide_banner",
		"-v", "error",
		"-xerror",
		"-err_detect", "crccheck",
		"-threads", "1",
		"-i", file,
		"-vn",
		"-f", "null",
		"-",
	)
	var stderr bytes.Buffer
	cmd.Stdout = io.Discard
	cmd.Stderr = &stderr
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("解码超时（超过 %s）", integrityDecodeTimeout)
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		if len(msg) > 500 {
			msg = msg[:500] + "…"
		}
		return fmt.Errorf("%s", msg)
	}
	return nil
}

// integrityFailureSig 是「同一个文件、同样的大小和修改时间」的指纹。
// 校验失败过的文件在没发生变化前不再重复解码，避免每分钟白跑一遍 ffmpeg。
type integrityFailureSig struct {
	Size  int64
	MTime int64
}

func integritySigOf(size int64, mtime int64) integrityFailureSig {
	return integrityFailureSig{Size: size, MTime: mtime}
}

func fileBase(path string) string { return filepath.Base(path) }

// FFmpeg 缺失是配置问题，自动入库每分钟都会碰到；只每 10 分钟提醒一次，
// 避免日志被同一句话刷满。
var lastFFmpegWarnUnix atomic.Int64

func warnFFmpegMissing(msg string) {
	now := time.Now().Unix()
	for {
		last := lastFFmpegWarnUnix.Load()
		if now-last < 600 {
			return
		}
		if lastFFmpegWarnUnix.CompareAndSwap(last, now) {
			store.Logf("WARN", msg)
			return
		}
	}
}
