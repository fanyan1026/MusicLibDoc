package httpapi

// 全曲谱面接口：打开频谱弹窗时算一次，同时返回「全曲平均曲线」和「全曲时频谱」。
//
// 与 /api/track/spectrum 的分工：
//   - 扫描判定走三段抽样（8s × 3），结果入库，弹窗里显示的判定就来自那里；
//   - 这里是手动查看，整首逐帧，900×256 字节 ≈ 230KB，算一次 1-5 秒。
// 因此不缓存也不落库：算完直接发给前端，弹窗关掉数据就没了。
// 用 1 个槽位的信号量串行化，避免几个人同时点把 NAS 的 CPU 打满。

import (
	"context"
	"errors"
	"net/http"

	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func (s *Server) trackFullSpectrum(r *http.Request) (httpkit.Response, error) {
	rec, err := s.trackByIDError(r, r.URL.Query().Get("track"), lyricsPathOutsideMsg)
	if err != nil {
		return httpkit.Response{}, err
	}
	path := rec.Path
	if path == "" {
		return httpkit.Response{}, httpkit.NewHandlerError(400, "track_no_path", "曲目没有音频路径", nil)
	}
	// 与试听共用同一套解析（设置优先、不可用时退回 PATH）：
	// 设置里路径填错时，检测任务会明确报错，频谱不该反过来报「找不到 ffmpeg」。
	ffmpegPath, ffprobePath := findFFmpeg(), findFFprobe()
	if ffmpegPath == "" || ffprobePath == "" {
		return httpkit.Response{}, httpkit.NewHandlerError(503, "lossless_no_ffmpeg", "服务器上找不到 ffmpeg/ffprobe，无法做频谱分析", nil)
	}
	out, err := s.appSvc().Media.TrackFullSpectrum(r.Context(), rec, ffmpegPath, ffprobePath)
	if err != nil {
		// 用户关掉弹窗/刷新页面时请求会被取消，此时没有人在等结果，不必再回包。
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return httpkit.Response{}, httpkit.ErrAborted
		}
		return httpkit.Response{}, httpkit.NewHandlerError(422, "spectrum_failed", "频谱分析失败："+err.Error(), model.NoteParams{"detail": err.Error()})
	}
	return httpkit.Response{Body: out}, nil
}
