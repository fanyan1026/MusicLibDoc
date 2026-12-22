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
	"encoding/base64"
	"errors"
	"net/http"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/lossless"
)

const (
	spectroWidth  = 900
	spectroHeight = 256
	// spectroBins 与曲线接口一致：512 点足够画出断崖位置。
	spectroBins = 512
)

var spectroSem = make(chan struct{}, 1)

func (s *Server) handleTrackFullSpectrum(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		WriteErrC(w, http.StatusMethodNotAllowed, "method_get_only", "只支持 GET", nil)
		return
	}
	rec, ok := s.lyricsTrack(w, r)
	if !ok {
		return
	}
	path := core.Str(rec["path"])
	if path == "" {
		WriteErrC(w, 400, "track_no_path", "曲目没有音频路径", nil)
		return
	}
	// 与试听共用同一套解析（设置优先、不可用时退回 PATH）：
	// 设置里路径填错时，检测任务会明确报错，频谱不该反过来报「找不到 ffmpeg」。
	ffmpegPath, ffprobePath := findFFmpeg(), findFFprobe()
	if ffmpegPath == "" || ffprobePath == "" {
		WriteErrC(w, 503, "lossless_no_ffmpeg", "服务器上找不到 ffmpeg/ffprobe，无法做频谱分析", nil)
		return
	}
	out, err := fullSpectrumServe(r.Context(), path, ffmpegPath, ffprobePath)
	if err != nil {
		// 用户关掉弹窗/刷新页面时请求会被取消，此时没有人在等结果，不必再回包。
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return
		}
		WriteErrC(w, 422, "spectrum_failed", "频谱分析失败："+err.Error(), map[string]any{"detail": err.Error()})
		return
	}
	if v, ok := rec["lossless"].(map[string]any); ok {
		attachStored(out, v)
	}
	WriteJSON(w, 200, out)
}

// fullSpectrumServe 串行算一次全曲谱面。排队可取消：前一张正在算时，
// 等的人一关弹窗（ctx 取消）就退出，不再白占一个位置、也不白算一遍。
// 注意：拿到槽位后 FullAt 不接收 ctx，算的这几秒（600 秒曲目实测约 3-5 秒）不响应取消，
// 会一路算完再释放槽位；单用户场景可接受，多人并发时第二位要等前一位算完。
func fullSpectrumServe(ctx context.Context, path, ffmpegPath, ffprobePath string) (map[string]any, error) {
	// 排到槽位之前就退出，不留空占位。
	select {
	case spectroSem <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-spectroSem }()
	fs, err := lossless.FullAt(ffmpegPath, ffprobePath, path, spectroWidth, spectroHeight, spectroBins)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"rate":       fs.Rate,
		"nyquist_hz": fs.NyquistHz,
		"seconds":    fs.Seconds,
		"width":      fs.Width,
		"height":     fs.Height,
		"frame":      fs.Frame,
		"hop":        fs.Hop,
		"freqs":      fs.Freqs,
		"db":         fs.DB,
		"cutoff_hz":  fs.CutoffHz,
		"data":       base64.StdEncoding.EncodeToString(fs.Data),
	}, nil
}
