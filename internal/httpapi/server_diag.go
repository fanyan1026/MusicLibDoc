package httpapi

// 诊断路由：目录探测、Cookie 检测、网络探测、音频自检。
// 音频自检的步骤函数（basics/stat/probe/playPath）都在这里，便于对照排障。
// 封面自检的文本报告由 internal/app 输出。

import (
	"net/http"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
)

type okResponse struct {
	OK bool `json:"ok"`
}

func (s *Server) dirProbe(r *http.Request) (httpkit.Response, error) {
	if GatewayViewer(r) {
		return httpkit.Response{}, httpkit.NewHandlerError(http.StatusForbidden, "viewer_dirprobe_denied", "只读访客不能使用目录权限体检", nil)
	}
	// 一次拿到 results + at + running：三者分开读时，体检完成或清理的瞬间
	// 会出现「未体检 + 已有结果」或「空结果 + 有时间」，前端会停止轮询或显示旧结果。
	// pending 告警只在真正渲染体检区的 GET 请求里消费；HEAD 探活不能有副作用。
	consume := r.Method == http.MethodGet && r.URL.Query().Get("consume_warnings") == "1"
	return httpkit.Response{Body: s.appSvc().Diag.DirProbeSnapshot(consume)}, nil
}

func (s *Server) handleDirProbeFailed(w http.ResponseWriter, r *http.Request) {
	if GatewayViewer(r) {
		WriteErrC(w, http.StatusForbidden, "viewer_dirprobe_denied", "只读访客不能查看目录权限体检", nil)
		return
	}
	if r.Method != http.MethodGet {
		WriteErrC(w, 405, "method_get_only", "请用 GET", nil)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="dirprobe-failed.txt"`)
	w.WriteHeader(200)
	_, _ = w.Write([]byte(s.appSvc().Diag.DirProbeFailedReport()))
}

func (s *Server) dirProbeRefresh(r *http.Request) (httpkit.Response, error) {
	if GatewayViewer(r) {
		return httpkit.Response{}, httpkit.NewHandlerError(http.StatusForbidden, "viewer_dirprobe_denied", "只读访客不能使用目录权限体检", nil)
	}
	return httpkit.Response{Body: app.DirProbeRefreshResponse{OK: true, AlreadyRunning: s.appSvc().Diag.RefreshDirProbe()}}, nil
}

func (s *Server) dirProbeCancel(r *http.Request) (httpkit.Response, error) {
	if GatewayViewer(r) {
		return httpkit.Response{}, httpkit.NewHandlerError(http.StatusForbidden, "viewer_dirprobe_denied", "只读访客不能使用目录权限体检", nil)
	}
	s.appSvc().Diag.CancelDirProbe()
	return httpkit.Response{Body: okResponse{OK: true}}, nil
}

func (s *Server) cookieCheck(r *http.Request) (httpkit.Response, error) {
	if r.Method != "POST" {
		return httpkit.Response{}, httpkit.NewHandlerError(405, "method_post_only", "只支持 POST", nil)
	}
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	return httpkit.Response{Body: s.appSvc().Diag.CookieCheck(r.Context(), body)}, nil
}

func (s *Server) netprobe(r *http.Request) (httpkit.Response, error) {
	return httpkit.Response{Body: s.appSvc().Diag.NetProbe(netProbeHosts)}, nil
}

// diagAudio 还原旧兼容入口 /api/diag/audio 的诊断结果。响应字段随 step
// 动态变化（track_missing/open_failed/...），刻意保留 map[string]any 兼容 DTO，
// 不参与导出 API 的 typed map 收口；新接口不要再照此扩展动态 map。
func (s *Server) diagAudio(r *http.Request) (httpkit.Response, error) {
	if GatewayViewer(r) {
		return httpkit.Response{}, httpkit.NewHandlerError(http.StatusForbidden, "viewer_diag_denied", "只读访客不能使用诊断接口", nil)
	}
	id := r.URL.Query().Get("track")
	out := s.appSvc().Diag.DiagAudio(id, app.DiagAudioDeps{
		ACLAllows: func(path string) bool { return aclAllows(r, path) },
		Probe:     audioProber.Probe,
		FlacFix:   playCache.FlacFix,
	})
	return httpkit.Response{Body: out}, nil
}

func (s *Server) handleDiagCover(w http.ResponseWriter, r *http.Request) {
	if GatewayViewer(r) {
		WriteErrC(w, http.StatusForbidden, "viewer_diag_denied", "只读访客不能使用诊断接口", nil)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	s.appSvc().Diag.WriteDiagCoverReport(w)
}

// registerDiagRoutes routes: 目录体检、网络探测、音频与封面诊断。
func (s *Server) registerDiagRoutes(mux *http.ServeMux) {
	// 目录访问体检：只返回用户手动触发过的全库体检结果，绝不自动探测。
	// 没体检过时 probed=false，前端显示「未体检」，不默认给全库打绿勾。
	// 只读访客不能看：结果含音乐目录的绝对路径，且排错是管理员职责。
	mux.HandleFunc("/api/dirprobe", RequireAuth(httpkit.Handle(s.dirProbe)))
	// 完整失败目录清单（纯文本下载）。体检结果里被截断的部分只能从这里拿到；
	// 内容包含完整文件系统路径，和 /api/dirprobe 一样拒绝只读访客。
	mux.HandleFunc("/api/dirprobe/failed", RequireAuth(s.handleDirProbeFailed))
	// 手动全库体检：后台遍历所有音乐目录（会唤醒磁盘），不设目录上限。
	// 已有一轮在跑时 TryLock 会被拒绝，返回 already_running，不让用户误以为已触发。
	mux.HandleFunc("/api/dirprobe/refresh", RequireAuth(httpkit.Handle(s.dirProbeRefresh)))
	// 取消正在进行的全库体检：保留上一次的完整结果，不写入半份结论。
	mux.HandleFunc("/api/dirprobe/cancel", RequireAuth(httpkit.Handle(s.dirProbeCancel)))
	// 【兼容 / 排查接口】Diagnostics: 打开 http://NAS:8899/api/diag/audio?track=<id> 看试听管线断在哪一步。
	// 逐段返回：曲目是否存在、库里的 path、stat 结果、是否在音乐目录、ACL、
	// 封面/转码判定与缓存路径、最终能否 os.Open。定位「试听 404」用。
	mux.HandleFunc("/api/diag/audio", RequireAuth(httpkit.Handle(s.diagAudio)))
	// Diagnostics: 打开 http://NAS:8899/api/diag/cover 看封面管线断在哪一步。
	mux.HandleFunc("/api/diag/cover", RequireAuth(s.handleDiagCover))
	mux.HandleFunc("/api/cookie/check", RequireAuth(httpkit.Handle(s.cookieCheck)))
	mux.HandleFunc("/api/netprobe", RequireAuth(httpkit.Handle(s.netprobe)))
}
