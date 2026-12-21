package httpapi

// 单张专辑整理：把一个专辑目录按模板搬到位，并返回逐曲目的处理结果。

import (
	"net/http"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// handleOrganizeOne 手动入库：人确认过的单条落位。
//
// 和自动整理的区别只有两点，其余校验完全共用：
//   - 目标路径由人给（预览算出来的，或者人改过的），不信规划；
//   - 允许显式覆盖已存在的同名文件（自动流程永远不给这个开关）。
//
// 目标在库内、扩展名不变、源存在且可读这些硬约束仍然由服务端再审一遍，
// 前端改路径不能绕过。
func (s *Server) handleOrganizeOne(w http.ResponseWriter, r *http.Request) {
	if !RequireWrite(w, r) {
		return
	}
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	deleteSource := storedOrganizeDeleteSource()
	if v, ok := body["delete_source"].(bool); ok {
		deleteSource = v
	}
	overwrite, _ := body["overwrite"].(bool)
	res, fail := app.ApplyOrganizeOne(app.OrganizeOneCommand{
		Src: strings.TrimSpace(core.Str(body["src"])), Dst: strings.TrimSpace(core.Str(body["dst"])),
		DeleteSource: deleteSource, Overwrite: overwrite, Cfg: store.LoadConfig(),
		CheckIntegrity: func(org core.Obj, src string) app.IngestIntegrityResult {
			ok, issue, warning := jobs.CheckIntegrityForIngestDetail(org, src)
			out := app.IngestIntegrityResult{OK: ok, Code: issue.API, Msg: issue.Text, Params: issue.Payload()}
			if warning != nil {
				out.Warning = &app.IngestIntegrityWarning{Text: warning.Text, Code: warning.Code, Params: warning.Params}
			}
			return out
		},
		RequestRescan: func(dir string) { jobs.RequestRescan(dir) },
	})
	if fail != nil {
		WriteErrC(w, fail.Status, fail.Code, fail.Msg, fail.Params)
		return
	}
	resp := outcomeResponse(res.Outcome)
	resp["dst"] = res.Dst
	resp["sidecars"] = len(res.Outcome.Sidecars)
	if res.Outcome.Status == organize.ExecPlaced {
		resp["ledger_warning"] = res.LedgerWarning
		resp["ledger_warning_code"] = res.LedgerWarningCode
		if len(res.LedgerWarningParams) > 0 {
			resp["ledger_warning_params"] = res.LedgerWarningParams
		}
		resp["integrity_warning"] = res.IntegrityWarning
		resp["integrity_warning_code"] = res.IntegrityWarningCode
		if len(res.IntegrityWarnParams) > 0 {
			resp["integrity_warning_params"] = res.IntegrityWarnParams
		}
	}
	WriteJSON(w, 200, resp)
}
