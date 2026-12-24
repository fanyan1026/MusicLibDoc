package playback

import (
	"path/filepath"
	"strings"
)

// PrepareDeps 是选源决策依赖的缓存/探测函数。由 HTTP 层注入，playback 不反向
// 依赖 cache 实现；测试可以用假函数直接覆盖每条分支。
type PrepareDeps struct {
	BadPicture     func(string) bool
	FlacFix        func(string) string
	Probe          func(identity, path string) ProbeInfo
	NeedsTranscode func(ProbeInfo) bool
	Mp3From        func(identity, path string) string
	M4A            func(string) string
}

// Prepared 是最终要交给 http.ServeContent 的文件与 MIME；ErrorCode 非空时
// 由 HTTP 层映射成 415，不在这里写响应。
type Prepared struct {
	Path      string
	Ctype     string
	ErrorCode string
}

// Prepare 决定试听应该发送原文件、去封面副本、转码 mp3 还是 faststart 副本。
// 顺序与旧 ServeAudio 一致：坏封面先修，再判是否超规格，最后处理 m4a。
func Prepare(path string, d PrepareDeps) Prepared {
	playPath := path
	ext := strings.ToLower(filepath.Ext(path))
	ctype := Ctype(path)
	if ext == ".flac" && d.BadPicture != nil && d.BadPicture(path) {
		if d.FlacFix != nil {
			if fixed := d.FlacFix(path); fixed != "" {
				playPath = fixed
			}
		}
	}
	// DSF / DFF 是 1-bit DSD，浏览器没有解码器，必须一律转 mp3。
	if ext == ".dsf" || ext == ".dff" {
		cached := d.mp3From(path, playPath)
		if cached == "" {
			return Prepared{ErrorCode: "play_dsd_ffmpeg_missing"}
		}
		return Prepared{Path: cached, Ctype: "audio/mpeg"}
	}
	// 浏览器没有 WMA 解码器，必须转码。
	if ext == ".wma" || ext == ".asf" {
		cached := d.mp3From(path, playPath)
		if cached == "" {
			return Prepared{ErrorCode: "play_wma_ffmpeg_missing"}
		}
		return Prepared{Path: cached, Ctype: "audio/mpeg"}
	}
	need := d.NeedsTranscode
	if need == nil {
		need = NeedsTranscode
	}
	probe := d.Probe
	if probe == nil {
		probe = func(string, string) ProbeInfo { return ProbeInfo{} }
	}
	// 探测缓存键锚定源文件身份：去封面/重排缓存可能被刷新 mtime，
	// 不能拿派生缓存自身的状态当键，否则每次试听都会重新探测。
	if need(probe(path, playPath)) {
		// 键锚定源文件：去封面产物命中时会被 touch，用它会永远 miss。
		cached := d.mp3From(path, playPath)
		if cached == "" {
			return Prepared{ErrorCode: "play_transcode_failed"}
		}
		return Prepared{Path: cached, Ctype: "audio/mpeg"}
	}
	if ext == ".m4a" || ext == ".m4b" || ext == ".mp4" || ext == ".aac" {
		// 普通 AAC 能解码，但 moov 在文件尾时读不到时长；重排只动元数据。
		if d.M4A != nil {
			if fixed := d.M4A(playPath); fixed != "" {
				playPath = fixed
			}
		}
	}
	return Prepared{Path: playPath, Ctype: ctype}
}

func (d PrepareDeps) mp3From(identity, path string) string {
	if d.Mp3From == nil {
		return ""
	}
	return d.Mp3From(identity, path)
}
