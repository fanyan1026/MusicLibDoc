package media

// ffmpeg / ffprobe 的发现逻辑已经收口到 internal/avio。这里保留 media 的
// 兼容入口，避免调用方一次性全部改 import；新代码应直接使用 avio.FindFFmpeg /
// avio.FindFFprobe。

import "github.com/fanyan1026/MusicLibDoc/internal/avio"

// FindFFmpeg 返回可执行的 ffmpeg 绝对路径；找不到时返回空串。
func FindFFmpeg() string { return avio.FindFFmpeg() }

// FindFFprobe 返回可执行的 ffprobe 绝对路径；找不到时返回空串。
func FindFFprobe() string { return avio.FindFFprobe() }
