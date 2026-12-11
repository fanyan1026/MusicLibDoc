package media

// ffmpeg / ffprobe 的发现逻辑只保留这一份。
//
// 之前试听（httpapi）和完整性校验（jobs）各自维护候选路径：试听能找到
// 飞牛 trim.media 自带的二进制，校验只查 /usr/bin 与 /usr/trim，于是会出现
// 「试听正常、手动入库全报找不到 ffmpeg」。两份清单合并后，两条链路必须
// 看到同一套结果。

import (
	"os"
	"os/exec"
)

var ffmpegCandidates = []string{
	"/usr/bin/ffmpeg",
	"/usr/local/bin/ffmpeg",
	"/usr/trim/lib/mediasrv/ffmpeg",
	"/usr/trim/bin/ffmpeg",
	"/usr/trim/ffmpeg",
	"/vol1/@appcenter/trim.media/bin/ffmpeg",
	"/var/apps/trim.media/target/bin/ffmpeg",
}

var ffprobeCandidates = []string{
	"/usr/bin/ffprobe",
	"/usr/local/bin/ffprobe",
	"/usr/trim/lib/mediasrv/ffprobe",
	"/usr/trim/bin/ffprobe",
	"/usr/trim/ffprobe",
	"/vol1/@appcenter/trim.media/bin/ffprobe",
	"/var/apps/trim.media/target/bin/ffprobe",
}

// FindFFmpeg 返回可执行的 ffmpeg 绝对路径；找不到时返回空串。
// 先查 PATH，再按飞牛/常见 NAS 的固定位置查找。
func FindFFmpeg() string { return findExecutable(ffmpegCandidates, "ffmpeg") }

// FindFFprobe 返回可执行的 ffprobe 绝对路径；找不到时返回空串。
func FindFFprobe() string { return findExecutable(ffprobeCandidates, "ffprobe") }

func findExecutable(candidates []string, name string) string {
	if p, err := exec.LookPath(name); err == nil && p != "" {
		return p
	}
	for _, p := range candidates {
		st, err := os.Stat(p)
		if err == nil && !st.IsDir() && st.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}
