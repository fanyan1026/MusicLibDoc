package httpapi

// CUE 分割的 HTTP 入口：解码参数、调用 app 用例、映射任务启动结果与错误。

import (
	"net/http"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func useCaseError(e *app.UseCaseError) error {
	if e == nil {
		return nil
	}
	if e.Status == 0 {
		return httpkit.ErrAborted
	}
	return httpkit.NewHandlerError(e.Status, e.Code, e.Message, e.Params)
}

// cueList 列出目录下的 cue（默认待整理目录），顺带把解析结果和候选整轨带出来。
func (s *Server) cueList(r *http.Request) (httpkit.Response, error) {
	res, cerr := s.appSvc().Organize.CueList(app.CueListInput{
		Dir:    r.URL.Query().Get("dir"),
		Viewer: GatewayViewer(r),
		ACL:    func(p string) bool { return aclAllows(r, p) },
	})
	if cerr != nil {
		return httpkit.Response{}, useCaseError(cerr)
	}
	return httpkit.Response{Body: res}, nil
}

type cueSplitResponse struct {
	OK     bool              `json:"ok"`
	Job    model.JobSnapshot `json:"job"`
	OutDir string            `json:"out_dir"`
}

type cueTagResponse struct {
	OK     bool              `json:"ok"`
	Job    model.JobSnapshot `json:"job"`
	Tracks int               `json:"tracks"`
}

// cueSplit 起一个分割任务。
func (s *Server) cueSplit(r *http.Request) (httpkit.Response, error) {
	if err := requireWriteError(r); err != nil {
		return httpkit.Response{}, err
	}
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	if err := boolFieldsError(body, "resume"); err != nil {
		return httpkit.Response{}, err
	}
	cuePath := strings.TrimSpace(core.Str(body["cue"]))
	audio := strings.TrimSpace(core.Str(body["audio"]))
	out := strings.TrimSpace(core.Str(body["out_dir"]))
	resume := false
	if b, ok := body["resume"].(bool); ok {
		resume = b
	}
	plan, cerr := s.appSvc().Organize.CueSplitPlan(app.CueSplitInput{Cue: cuePath, Audio: audio, OutDir: out})
	if cerr != nil {
		return httpkit.Response{}, useCaseError(cerr)
	}
	// 先抢任务槽位再建目录：抢不到返回 409 时不能在待整理目录里留下空壳。
	// 目录本身由 cue.Split 在真正开切时创建。
	job := s.manager().StartCueSplit(cuePath, audio, plan.OutDir, resume)
	if job == nil {
		return httpkit.Response{}, httpkit.NewHandlerError(409, "cue_busy", "已有分割任务、扫描或整理任务在进行，请等它结束", nil)
	}
	return httpkit.Response{Body: cueSplitResponse{OK: true, Job: job.Snapshot(), OutDir: plan.OutDir}}, nil
}

// cueTag 给「一轨一个文件」的 cue 补标签 + 改名，不分割。
func (s *Server) cueTag(r *http.Request) (httpkit.Response, error) {
	if err := requireWriteError(r); err != nil {
		return httpkit.Response{}, err
	}
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	cuePath := strings.TrimSpace(core.Str(body["cue"]))
	tracks, cerr := s.appSvc().Organize.CueTagPlan(cuePath)
	if cerr != nil {
		return httpkit.Response{}, useCaseError(cerr)
	}
	job := s.manager().StartCueTag(cuePath)
	if job == nil {
		return httpkit.Response{}, httpkit.NewHandlerError(409, "cue_busy", "已有 CUE 任务、扫描或整理任务在进行，请等它结束", nil)
	}
	return httpkit.Response{Body: cueTagResponse{OK: true, Job: job.Snapshot(), Tracks: tracks}}, nil
}

// registerCueRoutes routes: CUE 整轨预览、分割与写标签。
func (s *Server) registerCueRoutes(mux *http.ServeMux) {
	// CUE 分割：整轨 + .cue → 分轨，落在待整理目录里等入库。
	mux.HandleFunc("/api/cue/list", RequireAuth(httpkit.Handle(s.cueList)))
	mux.HandleFunc("/api/cue/split", RequireAuth(httpkit.Handle(s.cueSplit)))
	mux.HandleFunc("/api/cue/tag", RequireAuth(httpkit.Handle(s.cueTag)))
}
