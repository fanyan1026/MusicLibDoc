package httpapi

// 诊断类只读接口：运行日志尾读、曲库问题清单导出（CSV）。
// 日志切尾与报告生成已下沉到 app，这里只做权限/方法/下载头。

import (
	"net/http"

	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
)

type logsResponse struct {
	Text string `json:"text"`
}

func (s *Server) logs(r *http.Request) (httpkit.Response, error) {
	return httpkit.Response{Body: logsResponse{Text: s.appSvc().Diag.LogsText()}}, nil
}

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	if !requireGetOnly(w, r) {
		return
	}
	// 报告是整库诊断导出，含每首曲目的 issue 详情与歌词文件名：只读访客不
	// 能像管理员一样把整库问题清单拉走。
	if GatewayViewer(r) {
		WriteErrC(w, http.StatusForbidden, "viewer_report_denied", "只读访客不能导出诊断报告", nil)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename=MusicLibDoc-report.csv")
	s.appSvc().Diag.WriteReportCSV(w)
}
