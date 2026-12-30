package httpapi

// 歌手地区的 HTTP 入口：列表、手工归类、缓存忘记与地区识别任务启动。
// 列表/配置/缓存操作已下沉到 app，这里只做鉴权、请求解码与响应映射。

import (
	"net/http"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

type regionCheckResponse struct {
	OK  bool              `json:"ok"`
	Job model.JobSnapshot `json:"job"`
}

type regionForgetResponse struct {
	OK   bool `json:"ok"`
	Left int  `json:"left"`
}

type libraryTopDirsResponse struct {
	Names []string `json:"names"`
	Roots []string `json:"roots"`
}

// regionCheck 启动歌手地区识别任务。请求体 {"force":true} 时强制联网
// 重查内置清单和此前没查到的艺人。
func (s *Server) regionCheck(r *http.Request) (httpkit.Response, error) {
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
	job := s.manager().StartRegionCheckWithOptions(jobs.RegionOptions{Force: force})
	if job == nil {
		return httpkit.Response{}, httpkit.NewHandlerError(409, "region_check_busy", "识别任务已在运行，等它跑完再点", nil)
	}
	return httpkit.Response{Body: regionCheckResponse{OK: true, Job: job.Snapshot()}}, nil
}

// regions 返回地区缓存与映射统计。
func (s *Server) regions(r *http.Request) (httpkit.Response, error) {
	return httpkit.Response{Body: s.appSvc().Config.Regions()}, nil
}

// regionManual 手工把某位艺人归到某个类别（或清空恢复自动判定）。
func (s *Server) regionManual(r *http.Request) (httpkit.Response, error) {
	if err := requireWriteError(r); err != nil {
		return httpkit.Response{}, err
	}
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	if fail := s.appSvc().Config.SetRegionManual(app.RegionManualCommand{
		Artist:   core.Str(body["artist"]),
		Category: core.Str(body["category"]),
	}); fail != nil {
		return httpkit.Response{}, httpkit.NewHandlerError(fail.Status, fail.Code, fail.Message, fail.Params)
	}
	return httpkit.Response{Body: okResponse{OK: true}}, nil
}

// regionForget 删掉缓存里的一条，下次识别会重新查。
func (s *Server) regionForget(r *http.Request) (httpkit.Response, error) {
	if err := requireWriteError(r); err != nil {
		return httpkit.Response{}, err
	}
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	out, fail := s.appSvc().Config.ForgetRegion(app.ForgetRegionCommand{Artist: core.Str(body["artist"])})
	if fail != nil {
		return httpkit.Response{}, httpkit.NewHandlerError(fail.Status, fail.Code, fail.Message, fail.Params)
	}
	return httpkit.Response{Body: regionForgetResponse{OK: true, Left: out.Left}}, nil
}

// libraryTopDirs 列出库根下的第一层文件夹名，候选由服务层算，这里只回写。
// 只读访客只拿文件夹名：roots 是音乐目录的 NAS 绝对路径，和 /api/config 里
// 刻意抹掉的 music_dirs 属于同一类信息，不能从这个口子漏出去。
func (s *Server) libraryTopDirs(r *http.Request) (httpkit.Response, error) {
	names, roots := s.appSvc().Catalog.TopDirs()
	if GatewayViewer(r) {
		roots = []string{}
	}
	return httpkit.Response{Body: libraryTopDirsResponse{Names: names, Roots: roots}}, nil
}

// registerRegionRoutes routes: 歌手地区标记与别名建议。
func (s *Server) registerRegionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/artist-aliases/suggest", RequireAuth(httpkit.Handle(s.artistAliasSuggest)))
	mux.HandleFunc("/api/artist-regions", RequireAuth(httpkit.Handle(s.regions)))
	mux.HandleFunc("/api/artist-regions/check", RequireAuth(httpkit.Handle(s.regionCheck)))
	mux.HandleFunc("/api/artist-regions/forget", RequireAuth(httpkit.Handle(s.regionForget)))
	mux.HandleFunc("/api/artist-regions/manual", RequireAuth(httpkit.Handle(s.regionManual)))
}

// artistAliasSuggest 处理歌手别名建议：联网查询慢，走后台任务，接口只回 job 快照。
func (s *Server) artistAliasSuggest(r *http.Request) (httpkit.Response, error) {
	if err := requireWriteError(r); err != nil {
		return httpkit.Response{}, err
	}
	// 联网别名查询最多跑 120 秒，同步接口会被飞牛网关判 504。
	// 改为后台任务：秒回 job 快照，结果通过 /api/job 的 summary 取回。
	j := s.manager().StartArtistAliases()
	if j == nil {
		return httpkit.Response{}, httpkit.NewHandlerError(429, "too_many_jobs", "别名查询排队过多，请稍后再试", nil)
	}
	return httpkit.Response{Body: j.Snapshot()}, nil
}
