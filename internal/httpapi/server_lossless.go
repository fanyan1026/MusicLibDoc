package httpapi

// 真假无损检测的入口与频谱接口。
//
// 检测本身是任务（(*jobs.Manager).StartLossless），这里是启动按钮；
// 单段频谱与全曲时频谱的计算、缓存由 app.Service 承担。

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/auditmeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func (s *Server) losslessStart(r *http.Request) (httpkit.Response, error) {
	if r.Method != http.MethodPost {
		return httpkit.Response{}, httpkit.NewHandlerError(http.StatusMethodNotAllowed, "method_post_only", "该接口只支持 POST", nil)
	}
	if err := requireWriteError(r); err != nil {
		return httpkit.Response{}, err
	}
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	if err := boolFieldsError(body, "force"); err != nil {
		return httpkit.Response{}, err
	}
	force, _ := body["force"].(bool)
	limit := 0
	if v, ok := body["limit"]; ok {
		limit = int(core.NumOr(v, 0))
	}
	albumIDs := core.ParseStringList(body["album_ids"])
	var started *jobs.Job
	snap, uerr := s.appSvc().Media.LosslessStart(force, limit, albumIDs, app.LosslessStartDeps{
		Busy: jobs.LosslessJobBusy,
		Start: func(force bool, limit int, albumIDs []string) *model.JobSnapshot {
			started = s.manager().StartLosslessAlbums(force, limit, albumIDs)
			if started == nil {
				return nil
			}
			v := started.Snapshot()
			return &v
		},
	})
	if uerr != nil {
		return httpkit.Response{}, useCaseError(uerr)
	}
	// 动作码与统一审计登记表共用同一项，避免同一次操作出现两个码。
	a := auditmeta.ForPath("/api/lossless")
	auditDetail(r, a.Label, a.Code, started.ID, started.Title)
	return httpkit.Response{Body: snap}, nil
}

// trackSpectrum 返回单曲某一段的频谱曲线与判定。
// ?track=<id> 与歌词接口同口径（曲库内 + ACL 校验），?seg=0..2 选采样段。
// 前端频谱弹窗的「单帧」页签会主动请求这条接口（见 webapp/src/components/spectrum.tsx）。
func (s *Server) trackSpectrum(r *http.Request) (httpkit.Response, error) {
	rec, err := s.trackByIDError(r, r.URL.Query().Get("track"), lyricsPathOutsideMsg)
	if err != nil {
		return httpkit.Response{}, err
	}
	path := rec.Path
	if path == "" {
		return httpkit.Response{}, httpkit.NewHandlerError(400, "track_no_path", "曲目没有音频路径", nil)
	}
	// 与试听/时频谱共用同一套解析：设置优先，设置项不可用时退回 PATH。
	ffmpegPath, ffprobePath := findFFmpeg(), findFFprobe()
	if ffmpegPath == "" || ffprobePath == "" {
		return httpkit.Response{}, httpkit.NewHandlerError(503, "lossless_no_ffmpeg", "服务器上找不到 ffmpeg/ffprobe，无法做频谱分析", nil)
	}
	out, err := s.appSvc().Media.TrackSpectrum(rec, ffmpegPath, ffprobePath, spectrumSeg(r))
	if err != nil {
		return httpkit.Response{}, httpkit.NewHandlerError(422, "spectrum_failed", "频谱分析失败："+err.Error(), model.NoteParams{"detail": err.Error()})
	}
	return httpkit.Response{Body: out}, nil
}

// spectrumSeg 解析 ?seg：不传就是 99（中间段），由 lossless 内部夹到有效段号。
func spectrumSeg(r *http.Request) int {
	v := strings.TrimSpace(r.URL.Query().Get("seg"))
	if v == "" {
		return 99
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 99
	}
	return n
}

func (s *Server) registerLosslessRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/lossless", RequireAuth(httpkit.Handle(s.losslessStart)))
	mux.HandleFunc("/api/track/spectrum", RequireAuth(httpkit.Handle(s.trackSpectrum)))
	mux.HandleFunc("/api/track/fullspectrum", RequireAuth(httpkit.Handle(s.trackFullSpectrum)))
}
