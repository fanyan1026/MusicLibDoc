package playback

import (
	"context"
	"path/filepath"
	"strings"
)

// PrepareDeps 是选源决策依赖的缓存/探测函数。由 HTTP 层注入，playback 不反向
// 依赖 cache 实现；测试可以用假函数直接覆盖每条分支。
// FlacFixCtx/ProbeCtx/Mp3FromCtx/M4ACtx 是可取消版本，优先于旧字段使用；
// 旧字段保留给现有测试与不需要取消的调用方。
type PrepareDeps struct {
	BadPicture     func(string) bool
	FlacFix        func(string) string
	Probe          func(identity, path string) ProbeInfo
	NeedsTranscode func(ProbeInfo) bool
	Mp3From        func(identity, path string) string
	M4A            func(string) string

	FlacFixCtx func(context.Context, string) string
	ProbeCtx   func(context.Context, string, string) (ProbeInfo, bool)
	Mp3FromCtx func(context.Context, string, string) string
	M4ACtx     func(context.Context, string) string
}

// Prepared 是最终要交给 http.ServeContent 的文件与 MIME；ErrorCode 非空时
// 由 HTTP 层映射成 415/503，不在这里写响应。
type Prepared struct {
	Path      string
	Ctype     string
	ErrorCode string
}

// Prepare 决定试听应该发送原文件、去封面副本、转码 mp3 还是 faststart 副本。
// 顺序与旧 ServeAudio 一致：坏封面先修，再判是否超规格，最后处理 m4a。
func Prepare(path string, d PrepareDeps) Prepared {
	return PrepareContext(context.Background(), path, d)
}

// PrepareContext 与 Prepare 相同，但探测/修封面/转码/faststart 都响应 ctx 取消；
// 探测未完成（超时/取消）时返回错误码而不是把零值规格当普通音频直出。
func PrepareContext(ctx context.Context, path string, d PrepareDeps) Prepared {
	if ctx == nil {
		ctx = context.Background()
	}
	if ctx.Err() != nil {
		return Prepared{ErrorCode: "play_request_canceled"}
	}
	playPath := path
	ext := strings.ToLower(filepath.Ext(path))
	ctype := Ctype(path)
	if ext == ".flac" && d.BadPicture != nil && d.BadPicture(path) {
		if fixed, ok := d.flacFix(ctx, path); ok && fixed != "" {
			playPath = fixed
		}
		if ctx.Err() != nil {
			return Prepared{ErrorCode: "play_request_canceled"}
		}
	}
	// DSF / DFF 是 1-bit DSD，浏览器没有解码器，必须一律转 mp3。
	if ext == ".dsf" || ext == ".dff" {
		cached := d.mp3From(ctx, path, playPath)
		if ctx.Err() != nil {
			return Prepared{ErrorCode: "play_request_canceled"}
		}
		if cached == "" {
			return Prepared{ErrorCode: "play_dsd_ffmpeg_missing"}
		}
		return Prepared{Path: cached, Ctype: "audio/mpeg"}
	}
	// 浏览器没有 WMA 解码器，必须转码。
	if ext == ".wma" || ext == ".asf" {
		cached := d.mp3From(ctx, path, playPath)
		if ctx.Err() != nil {
			return Prepared{ErrorCode: "play_request_canceled"}
		}
		if cached == "" {
			return Prepared{ErrorCode: "play_wma_ffmpeg_missing"}
		}
		return Prepared{Path: cached, Ctype: "audio/mpeg"}
	}
	need := d.NeedsTranscode
	if need == nil {
		need = NeedsTranscode
	}
	info, completed := d.probe(ctx, path, playPath)
	if ctx.Err() != nil {
		return Prepared{ErrorCode: "play_request_canceled"}
	}
	if !completed {
		return Prepared{ErrorCode: "play_probe_unavailable"}
	}
	// 探测缓存键锚定源文件身份：去封面/重排缓存可能被刷新 mtime，
	// 不能拿派生缓存自身的状态当键，否则每次试听都会重新探测。
	if need(info) {
		// 键锚定源文件：去封面产物命中时会被 touch，用它会永远 miss。
		cached := d.mp3From(ctx, path, playPath)
		if ctx.Err() != nil {
			return Prepared{ErrorCode: "play_request_canceled"}
		}
		if cached == "" {
			return Prepared{ErrorCode: "play_transcode_failed"}
		}
		return Prepared{Path: cached, Ctype: "audio/mpeg"}
	}
	if ext == ".m4a" || ext == ".m4b" || ext == ".mp4" || ext == ".aac" {
		// 普通 AAC 能解码，但 moov 在文件尾时读不到时长；重排只动元数据。
		if fixed, ok := d.m4a(ctx, playPath); ok && fixed != "" {
			playPath = fixed
		}
		if ctx.Err() != nil {
			return Prepared{ErrorCode: "play_request_canceled"}
		}
	}
	return Prepared{Path: playPath, Ctype: ctype}
}

func (d PrepareDeps) flacFix(ctx context.Context, path string) (string, bool) {
	if d.FlacFixCtx != nil {
		return d.FlacFixCtx(ctx, path), true
	}
	if d.FlacFix == nil {
		return "", false
	}
	return d.FlacFix(path), true
}

func (d PrepareDeps) probe(ctx context.Context, identity, path string) (ProbeInfo, bool) {
	if d.ProbeCtx != nil {
		return d.ProbeCtx(ctx, identity, path)
	}
	if d.Probe != nil {
		return d.Probe(identity, path), true
	}
	return ProbeInfo{}, true
}

func (d PrepareDeps) mp3From(ctx context.Context, identity, path string) string {
	if d.Mp3FromCtx != nil {
		return d.Mp3FromCtx(ctx, identity, path)
	}
	if d.Mp3From == nil {
		return ""
	}
	return d.Mp3From(identity, path)
}

func (d PrepareDeps) m4a(ctx context.Context, path string) (string, bool) {
	if d.M4ACtx != nil {
		return d.M4ACtx(ctx, path), true
	}
	if d.M4A == nil {
		return "", false
	}
	return d.M4A(path), true
}
