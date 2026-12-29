package httpapi

// 单张专辑整理：把一个专辑目录按模板搬到位，并返回逐曲目的处理结果。

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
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
func (s *Server) organizeOne(r *http.Request) (httpkit.Response, error) {
	if err := requireWriteError(r); err != nil {
		return httpkit.Response{}, err
	}
	token, err := s.beginManualWriteError(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	defer jobs.ReleaseScanSlot("manual-write", token)
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	if err := boolFieldsError(body, "delete_source", "overwrite"); err != nil {
		return httpkit.Response{}, err
	}
	deleteSource := storedOrganizeDeleteSource()
	if v, ok := body["delete_source"].(bool); ok {
		deleteSource = v
	}
	overwrite, _ := body["overwrite"].(bool)
	cmdCfg, integrityCfg := organizeOneConfigFromSnapshot(store.LoadConfigSnapshot())
	if err := manualWriteLeaseError(token); err != nil {
		return httpkit.Response{}, err
	}
	res, fail := app.ApplyOrganizeOne(app.OrganizeOneCommand{
		Src: strings.TrimSpace(core.Str(body["src"])), Dst: strings.TrimSpace(core.Str(body["dst"])),
		DeleteSource: deleteSource, Overwrite: overwrite, Config: cmdCfg,
		CheckIntegrity: func(src string) app.IngestIntegrityResult {
			ok, issue, warning := jobs.CheckIntegrityForIngestDetail(integrityCfg, src)
			out := app.IngestIntegrityResult{OK: ok, Code: issue.API, Msg: issue.Text, Params: issue.Payload()}
			if warning != nil {
				out.Warning = &app.IngestIntegrityWarning{Text: warning.Text, Code: warning.Code, Params: warning.Params}
			}
			return out
		},
		RequestRescan: func(dir string) { jobs.RequestRescan(dir) },
		Alive:         manualWriteAlive(false, token),
	})
	if fail != nil {
		status := fail.Status
		if status <= 0 {
			status = http.StatusInternalServerError
		}
		return httpkit.Response{}, httpkit.NewHandlerError(status, fail.Code, fail.Msg, fail.Params)
	}
	invalidateOrganizePreview()
	return httpkit.Response{Body: buildOrganizeOneResponse(*res)}, nil
}

// buildOrganizeOneResponse 统一映射结果字段；告警可能在非 placed 分支产生
// （例如结果不明的待核对记录保存失败），因此不能只在 ExecPlaced 时透出。
// 空字段不序列化，避免前端把空串当成存在告警。
func buildOrganizeOneResponse(res app.OrganizeOneResult) organizeOneResponse {
	resp := organizeOneResponse{
		OutcomeReply: outcomeResponse(res.Outcome),
		Dst:          res.Dst, Sidecars: len(res.Outcome.Sidecars),
	}
	if res.LedgerWarning != "" {
		resp.LedgerWarning = stringPointer(res.LedgerWarning)
	}
	if res.LedgerWarningCode != "" {
		resp.LedgerWarningCode = stringPointer(res.LedgerWarningCode)
	}
	resp.LedgerWarningParams = rawParamsJSON(res.LedgerWarningParams)
	if res.IntegrityWarning != "" {
		resp.IntegrityWarning = stringPointer(res.IntegrityWarning)
	}
	if res.IntegrityWarningCode != "" {
		resp.IntegrityWarningCode = stringPointer(res.IntegrityWarningCode)
	}
	resp.IntegrityWarningParams = rawParamsJSON(res.IntegrityWarnParams)
	return resp
}

type organizeOneResponse struct {
	app.OutcomeReply
	Dst                    string          `json:"dst"`
	Sidecars               int             `json:"sidecars"`
	LedgerWarning          *string         `json:"ledger_warning,omitempty"`
	LedgerWarningCode      *string         `json:"ledger_warning_code,omitempty"`
	LedgerWarningParams    json.RawMessage `json:"ledger_warning_params,omitempty"`
	IntegrityWarning       *string         `json:"integrity_warning,omitempty"`
	IntegrityWarningCode   *string         `json:"integrity_warning_code,omitempty"`
	IntegrityWarningParams json.RawMessage `json:"integrity_warning_params,omitempty"`
}

func stringPointer(s string) *string { return &s }

func rawParamsJSON(params any) json.RawMessage {
	raw, err := json.Marshal(params)
	if err != nil || len(raw) == 0 || string(raw) == "{}" || string(raw) == "null" {
		return nil
	}
	return raw
}

// organizeOneConfigFromStore 从整库配置提取手动入库需要的目录与完整性设置。
func organizeOneConfigFromStore(cfg store.Obj) (app.OrganizeOneConfig, intake.IntegrityConfig) {
	org := organize.ConfigFromSnapshot(store.ConfigFromObj(cfg))
	return organizeOneConfigParts(org.Root, org.Inbox, store.MusicDirs(cfg), org.VerifyIntegrity, org.FFmpegPath)
}

// organizeOneConfigFromSnapshot 直接从类型化快照提取同一组手动入库配置，避免克隆整份配置。
func organizeOneConfigFromSnapshot(cfg *store.Config) (app.OrganizeOneConfig, intake.IntegrityConfig) {
	org := cfg.Organize
	var verify *bool
	if org.VerifyIntegritySet {
		v := org.VerifyIntegrity
		verify = &v
	}
	return organizeOneConfigParts(
		strings.TrimSpace(org.Root),
		strings.TrimSpace(org.Inbox),
		cfg.MusicRoots(),
		verify,
		strings.TrimSpace(org.FFmpegPath),
	)
}

func organizeOneConfigParts(root, inbox string, musicDirs []string, verify *bool, ffmpegPath string) (app.OrganizeOneConfig, intake.IntegrityConfig) {
	oneCfg := app.OrganizeOneConfig{
		Root:      root,
		Inbox:     inbox,
		MusicDirs: musicDirs,
	}
	integrity := intake.IntegrityConfig{
		Verify:     verify,
		FFmpegPath: ffmpegPath,
	}
	return oneCfg, integrity
}
