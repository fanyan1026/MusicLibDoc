package httpapi

// 本文件承接 server.go 里原本内联注册的登录/凭据类 handler。
// 抽出后 Handler 只剩路由表，单函数体量与单文件都可控。

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/auditmeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/notify"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

type viewerJobSnapshotView struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"`
	Status   string `json:"status"`
	Progress int    `json:"progress"`
	Total    int    `json:"total"`
	Elapsed  int    `json:"elapsed"`
	QueuePos *int   `json:"queue_pos,omitempty"`
}

type jobsListResponse struct {
	Running  any  `json:"running"`
	Queued   any  `json:"queued"`
	ScanBusy bool `json:"scan_busy"`
}

type jobMessageResponse struct {
	OK          bool   `json:"ok"`
	Message     string `json:"message"`
	MessageCode string `json:"message_code"`
}

type auditListResponse struct {
	Items []store.AuditEntry `json:"items"`
}

// viewerJobSnapshot 只保留只读访客可见的任务状态字段。
// 任务快照里的 logs/summary/events/message 可能带音乐目录绝对路径和错误详情，
// 与 /api/status 的脱敏口径保持一致。
func viewerJobSnapshot(raw model.JobSnapshot) viewerJobSnapshotView {
	out := viewerJobSnapshotView{
		ID: raw.ID, Kind: raw.Kind, Status: raw.Status,
		Progress: raw.Progress, Total: raw.Total, Elapsed: raw.Elapsed,
	}
	if raw.QueuePos != nil {
		v := *raw.QueuePos
		out.QueuePos = &v
	}
	return out
}

func viewerJobList(list []model.JobSnapshot) []viewerJobSnapshotView {
	if list == nil {
		return nil
	}
	out := make([]viewerJobSnapshotView, 0, len(list))
	for _, item := range list {
		out = append(out, viewerJobSnapshot(item))
	}
	return out
}

func (s *Server) jobOne(r *http.Request) (httpkit.Response, error) {
	id := r.URL.Query().Get("id")
	j := s.manager().Get(id)
	if j == nil {
		return httpkit.Response{}, httpkit.NewHandlerError(404, "job_not_found", "任务不存在", nil)
	}
	viewer := GatewayViewer(r)
	// ?after=N 只回 seq > N 的事件：客户端（1 秒轮询）按上次拿到的
	// event_seq 增量拉取，不必每秒重复传输整段事件流。不带该参数时返回全量。
	if after, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("after"))); err == nil && after > 0 {
		snap := j.SnapshotAfter(after)
		if viewer {
			return httpkit.Response{Body: viewerJobSnapshot(snap)}, nil
		}
		return httpkit.Response{Body: snap}, nil
	}
	snap := j.Snapshot()
	if viewer {
		return httpkit.Response{Body: viewerJobSnapshot(snap)}, nil
	}
	return httpkit.Response{Body: snap}, nil
}

func (s *Server) jobsList(r *http.Request) (httpkit.Response, error) {
	running, queued := s.manager().List()
	var runningOut, queuedOut any = running, queued
	if GatewayViewer(r) {
		runningOut = viewerJobList(running)
		queuedOut = viewerJobList(queued)
	}
	// scan_busy 是后端全局扫描槽位：别的浏览器/设备启动扫描、下载或整理时，
	// 当前页面没有对应 watcher，只有靠这个字段才能把「扫描音乐库」锁住，
	// 否则点下去就是 409。前端低频轮询它，本地任务仍走 1 秒轮询。
	return httpkit.Response{Body: jobsListResponse{Running: runningOut, Queued: queuedOut,
		ScanBusy: jobs.ScanSlotHeld()}}, nil
}

func (s *Server) jobRetry(r *http.Request) (httpkit.Response, error) {
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	j, err := s.manager().RetryFailedJob(core.Str(body["id"]))
	if err != nil {
		return httpkit.Response{}, httpkit.HandlerErrorFrom(400, err, "job_retry_failed")
	}
	auditDetail(r, "重试失败项", "job_retry", j.ID, j.Title)
	return httpkit.Response{Body: j.Snapshot()}, nil
}

// jobResume 按 id 继续/重跑一个已结束的扫描或全自动任务。
// 参数由服务端从任务保存的 Request 里取，前端只传 id：full 与专辑范围都不能靠
// 前端拼，猜错就会丢断点或把局部任务放大成整库。
func (s *Server) jobResume(r *http.Request) (httpkit.Response, error) {
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	j, err := s.manager().ResumeJob(core.Str(body["id"]))
	if err != nil {
		return httpkit.Response{}, httpkit.HandlerErrorFrom(400, err, "job_resume_failed")
	}
	a := auditmeta.ForPath("/api/job/resume")
	auditDetail(r, a.Label, a.Code, j.ID, j.Title)
	return httpkit.Response{Body: j.Snapshot()}, nil
}

func (s *Server) jobCancel(r *http.Request) (httpkit.Response, error) {
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	j := s.manager().Get(core.Str(body["id"]))
	if j == nil {
		return httpkit.Response{}, httpkit.NewHandlerError(404, "job_not_found", "任务不存在", nil)
	}
	if j.RequestCancel() {
		return httpkit.Response{Body: jobMessageResponse{OK: true, Message: "已请求取消，当前这一步做完就停",
			MessageCode: "job_cancel_requested"}}, nil
	}
	return httpkit.Response{Body: jobMessageResponse{OK: false, Message: "任务已经结束",
		MessageCode: "job_already_finished"}}, nil
}

func (s *Server) scanStart(r *http.Request) (httpkit.Response, error) {
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	if err := boolFieldsError(body, "full", "force", "force_recovery"); err != nil {
		return httpkit.Response{}, err
	}
	full, _ := body["full"].(bool)
	force, _ := body["force"].(bool)
	forceRecovery, _ := body["force_recovery"].(bool)
	if forceRecovery && !full {
		return httpkit.Response{}, httpkit.NewHandlerError(400, "force_recovery_requires_full", "强制恢复曲库只能用于完整扫描", nil)
	}
	if s.manager().ActiveByKind("scan") != nil || s.manager().ActiveByKind("auto") != nil {
		return httpkit.Response{}, httpkit.NewHandlerError(409, "scan_busy", "已有扫描任务在进行，等它完成后再扫", nil)
	}
	j := s.manager().StartScanWithRecovery(full, force, forceRecovery, "扫描曲库", core.Str(body["bi"]))
	if j == nil {
		return httpkit.Response{}, httpkit.NewHandlerError(409, "scan_busy", "已有扫描任务在进行，等它完成后再扫", nil)
	}
	return httpkit.Response{Body: j.Snapshot()}, nil
}

func (s *Server) fix(r *http.Request) (httpkit.Response, error) {
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	if err := boolFieldsError(body, "overwrite", "force", "zh_convert", "dry_run", "fill_meta"); err != nil {
		return httpkit.Response{}, err
	}
	title := core.Str(body["title"])
	if title == "" {
		title = "修复歌词"
	}
	j := s.manager().StartFix(fixRequestFromBody(body), title)
	if j == nil {
		return httpkit.Response{}, httpkit.NewHandlerError(409, "fix_busy", "已有修复任务在进行，等它完成后再试", nil)
	}
	return httpkit.Response{Body: j.Snapshot()}, nil
}

func fixRequestFromBody(body RequestBody) jobs.FixRequest {
	req := jobs.FixRequest{
		IDs:          core.ParseStringList(body["ids"]),
		HasIDs:       body["ids"] != nil,
		Actions:      core.ParseStringList(body["actions"]),
		ForceActions: core.ParseStringList(body["force_actions"]),
		Overwrite:    bodyBool(body["overwrite"]),
		Force:        bodyBool(body["force"]),
		Zh:           core.Str(body["zh"]),
		ZhConvert:    bodyBool(body["zh_convert"]),
		Bi:           core.Str(body["bi"]),
	}
	if b, ok := body["dry_run"].(bool); ok {
		req.DryRun = &b
	}
	if b, ok := body["fill_meta"].(bool); ok {
		req.FillMeta = &b
	}
	return req
}

func (s *Server) fixQuick(r *http.Request) (httpkit.Response, error) {
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	if err := boolFieldsError(body, "dry_run", "zh_convert", "fill_meta"); err != nil {
		return httpkit.Response{}, err
	}
	req := quickFixRequestFromBody(body)
	j := s.manager().StartQuickFix(req)
	if j == nil {
		return httpkit.Response{}, httpkit.NewHandlerError(409, "fix_busy", "已有修复任务在进行，等它完成后再试", nil)
	}
	return httpkit.Response{Body: j.Snapshot()}, nil
}

func quickFixRequestFromBody(body RequestBody) jobs.QuickFixRequest {
	req := jobs.QuickFixRequest{
		Codes:     core.ParseStringList(body["codes"]),
		Code:      core.Str(body["code"]),
		AlbumIDs:  core.ParseStringList(body["album_ids"]),
		ArtistIDs: core.ParseStringList(body["artist_ids"]),
		IDs:       core.ParseStringList(body["ids"]),
		Zh:        core.Str(body["zh"]),
		Bi:        core.Str(body["bi"]),
	}
	if b, ok := body["dry_run"].(bool); ok {
		req.DryRun = &b
	}
	if b, ok := body["zh_convert"].(bool); ok {
		req.ZhConvert = b
	}
	if b, ok := body["fill_meta"].(bool); ok {
		req.FillMeta = &b
	}
	return req
}

func autoRequestFromBody(body RequestBody) jobs.AutoRequest {
	req := jobs.AutoRequest{
		AlbumIDs:     core.ParseStringList(body["album_ids"]),
		IDs:          core.ParseStringList(body["ids"]),
		Full:         bodyBool(body["full"]),
		DryRun:       bodyBool(body["dry_run"]),
		Download:     bodyBoolPtr(body["download"]),
		LocalFix:     bodyBoolPtr(body["local_fix"]),
		TagFix:       bodyBoolPtr(body["tag_fix"]),
		AlbumMatch:   bodyBoolPtr(body["album_match"]),
		Instrumental: bodyBoolPtr(body["instrumental"]),
		Zh:           core.Str(body["zh"]),
		ZhConvert:    bodyBool(body["zh_convert"]),
		Bi:           core.Str(body["bi"]),
		FillMeta:     bodyBoolPtr(body["fill_meta"]),
		Title:        core.Str(body["title"]),
		TitleCode:    core.Str(body["title_code"]),
	}
	if params, ok := body["title_params"].(map[string]any); ok && len(params) > 0 {
		if encoded, err := json.Marshal(params); err == nil {
			req.TitleParams = encoded
		}
	}
	return req
}

func bodyBoolPtr(v interface{}) *bool {
	if b, ok := v.(bool); ok {
		return &b
	}
	return nil
}

func (s *Server) auto(r *http.Request) (httpkit.Response, error) {
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	if err := boolFieldsError(body, "full", "dry_run", "download", "local_fix", "tag_fix", "album_match", "instrumental", "zh_convert", "fill_meta"); err != nil {
		return httpkit.Response{}, err
	}
	title := core.Str(body["title"])
	if title == "" {
		title = "全自动整理"
	}
	if jobs.AutoScrapeBusy.Load() {
		return httpkit.Response{}, httpkit.NewHandlerError(409, "auto_scrape_busy", "自动刮削正在运行，请稍后再试", nil)
	}
	j := s.manager().StartAuto(autoRequestFromBody(body), title)
	if j == nil {
		return httpkit.Response{}, httpkit.NewHandlerError(409, "auto_job_busy", "已有扫描或全自动任务在运行", nil)
	}
	return httpkit.Response{Body: j.Snapshot()}, nil
}

func (s *Server) handleAutoScrape(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		snap := s.manager().AutoScrapeSnapshot()
		if GatewayViewer(r) {
			// 管理员看原文便于排障；访客只能看脱敏后的摘要与分段。
			snap.LastSummary = maskNoteText(snap.LastSummary)
			// 分段用定类型 helper 逐项脱敏，不需要对 interface{} 结果做断言：
			// 断言失败就跳过赋值会把未脱敏原文直接下发给访客（fail-open）。
			snap.LastSummaryParts = maskAutoScrapeParts(snap.LastSummaryParts)
		}
		WriteJSON(w, 200, snap)
		return
	case http.MethodPost:
		// 触发扫描是写操作：必须是 POST 且管理员（GET 只读状态，不受此限制）。
		if !RequireWrite(w, r) {
			return
		}
		// 继续走下面的触发逻辑。
	default:
		w.Header().Set("Allow", "GET, POST")
		WriteErrC(w, http.StatusMethodNotAllowed, "method_get_post_only", "该接口只支持 GET / POST", nil)
		return
	}
	// 「立即检查新增/变更」是远程挂载/网盘没有 inotify 时的人工补漏入口，
	// 不应被自动刮削总开关挡住；是否自动处理仍由 RunAutoScrapeCycle 内部
	// 的下载/修复选项决定。
	if s.manager().ActiveByKind("scan") != nil || s.manager().ActiveByKind("auto") != nil || s.manager().ActiveByKind("download") != nil {
		WriteErrC(w, 409, "auto_cycle_busy", "已有扫描、自动或下载任务在运行", nil)
		return
	}
	if !jobs.AutoScrapeBusy.CompareAndSwap(false, true) {
		WriteErrC(w, 409, "auto_cycle_busy", "已有扫描、自动或下载任务在运行", nil)
		return
	}
	go func() {
		defer func() { jobs.AutoScrapeBusy.Store(false) }()
		// 放在 busy 复位之后注册，recover 先跑，保证崩了也一定复位 busy。
		defer store.RecoverLog("自动周期任务", nil)
		s.manager().RunAutoScrapeCycle()
	}()
	WriteJSON(w, 200, jobMessageResponse{OK: true, Message: "已开始检查新增/变更曲目",
		MessageCode: "autoscrape_started"})
}

func (s *Server) verify(r *http.Request) (httpkit.Response, error) {
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	if err := boolFieldsError(body, "full"); err != nil {
		return httpkit.Response{}, err
	}
	req := verifyRequestFromBody(body)
	j := s.manager().StartVerify(req, "核对歌词内容")
	if j == nil {
		return httpkit.Response{}, httpkit.NewHandlerError(429, "too_many_jobs", "歌词核对排队过多，请稍后再试", nil)
	}
	return httpkit.Response{Body: j.Snapshot()}, nil
}

func verifyRequestFromBody(body RequestBody) jobs.VerifyRequest {
	req := jobs.VerifyRequest{
		AlbumIDs: core.ParseStringList(body["album_ids"]),
		IDs:      core.ParseStringList(body["ids"]),
		HasIDs:   body["ids"] != nil,
	}
	if b, ok := body["full"].(bool); ok {
		req.Full = b
	}
	return req
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		WriteErrC(w, 405, "method_get_only", "只支持 GET", nil)
		return
	}
	limit := auditLimitParam(r.URL.Query().Get("limit"))
	if limit < 1 || limit > 500 {
		limit = 100
	}
	WriteJSON(w, 200, auditListResponse{Items: store.ListAudit(limit)})
}

// auditLimitParam 解析 ?limit=：数字解析失败才回默认。旧的
// int(core.NumOr(查询串, 100)) 是「把字符串当数字」，永远返回 100，参数形同虚设。
func auditLimitParam(raw string) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil {
		return 100
	}
	return n
}

func (s *Server) notifyTest(r *http.Request) (httpkit.Response, error) {
	cfg := store.LoadConfig()
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	// 允许用当前表单里的值直接测试，不必先保存；凭据留空仍沿用已保存的值
	// （sanitizeConfigPatch 现在不会把空的只写字段放进 patch）。
	if raw, ok := body["notify"].(map[string]any); ok && len(raw) > 0 {
		patch := store.SanitizeConfigPatch(map[string]any{"notify": raw})
		cfg = store.MergeObj(cfg, patch)
	}
	// channel=email/wecom 时只测指定通道；不传则保持旧行为，两个通道都按启用状态测试。
	return httpkit.Response{Body: notify.SendNotifyTest(notify.ConfigFrom(cfg), core.Str(body["channel"]))}, nil
}

// registerJobRoutes routes: 任务查询/重试/取消与扫描入口。
func (s *Server) registerJobRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/job", RequireAuth(httpkit.Handle(s.jobOne)))
	mux.HandleFunc("/api/jobs", RequireAuth(httpkit.Handle(s.jobsList)))
	mux.HandleFunc("/api/job/retry", RequireAuth(httpkit.Handle(s.jobRetry)))
	mux.HandleFunc("/api/job/resume", RequireAuth(httpkit.Handle(s.jobResume)))
	mux.HandleFunc("/api/audit", RequireAuth(s.handleAudit))
	mux.HandleFunc("/api/job/cancel", RequireAuth(httpkit.Handle(s.jobCancel)))
	mux.HandleFunc("/api/scan", RequireAuth(httpkit.Handle(s.scanStart)))
	// 最近一次扫描的完整诊断清单（纯文本下载）。任务 summary 里的 skipped_dirs
	// 只保留前 200 条，被截断的跳过目录、可疑空根和不可访问的音乐根只能从这里
	// 拿到。内容包含完整文件系统路径，和目录体检一样拒绝只读访客。
	mux.HandleFunc("/api/scan/skipped", RequireAuth(s.handleScanSkipped))
	mux.HandleFunc("/api/scan/skipped/list", RequireAuth(s.handleScanDiagList))
}

// registerFixRoutes routes: 修复、下载、校验与自动匹配入口。
func (s *Server) registerFixRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/fix", RequireAuth(httpkit.Handle(s.fix)))
	mux.HandleFunc("/api/download", RequireAuth(httpkit.Handle(s.download)))
	mux.HandleFunc("/api/verify", RequireAuth(httpkit.Handle(s.verify)))
	mux.HandleFunc("/api/fix/quick", RequireAuth(httpkit.Handle(s.fixQuick)))
	mux.HandleFunc("/api/auto", RequireAuth(httpkit.Handle(s.auto)))
	mux.HandleFunc("/api/auto-scrape", RequireAuth(s.handleAutoScrape))
}

// 下载任务入口：把一批匹配结果交给 jobs 跑，接口本身只回快照。
func (s *Server) download(r *http.Request) (httpkit.Response, error) {
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	if err := boolFieldsError(body, "dry_run", "overwrite", "force_manual", "zh_convert", "fill_meta"); err != nil {
		return httpkit.Response{}, err
	}
	title := core.Str(body["title"])
	if title == "" {
		title = "匹配歌词"
	}
	j := s.manager().StartDownload(downloadRequestFromBody(body), title)
	if j == nil {
		return httpkit.Response{}, httpkit.NewHandlerError(409, "download_busy", "已有下载任务在进行，请等待完成后再试", nil)
	}
	return httpkit.Response{Body: j.Snapshot()}, nil
}

func downloadRequestFromBody(body RequestBody) jobs.DownloadRequest {
	req := jobs.DownloadRequest{
		IDs:          core.ParseStringList(body["ids"]),
		AlbumIDs:     core.ParseStringList(body["album_ids"]),
		OverwriteIDs: core.ParseStringList(body["overwrite_ids"]),
		HasIDs:       body["ids"] != nil,
		DryRun:       bodyBool(body["dry_run"]),
		Overwrite:    bodyBool(body["overwrite"]),
		Mode:         core.Str(body["mode"]),
		ForceManual:  bodyBool(body["force_manual"]),
		Zh:           core.Str(body["zh"]),
		ZhConvert:    bodyBool(body["zh_convert"]),
		Bi:           core.Str(body["bi"]),
	}
	if b, ok := body["fill_meta"].(bool); ok {
		req.FillMeta = &b
	}
	return req
}

func bodyBool(v interface{}) bool {
	b, _ := v.(bool)
	return b
}

// boolFieldsError 校验请求体里的可选布尔字段：缺省允许，但一旦出现就必须
// 是 JSON 布尔值。以前 lenient 的 `v.(bool)` 会把 "true"/1 静默当成 false，
// 可能把 dry_run=true 变成真实写盘，或把覆盖/强制选项悄悄关掉。
func boolFieldsError(body RequestBody, fields ...string) *httpkit.HandlerError {
	for _, field := range fields {
		v, ok := body[field]
		if !ok {
			continue
		}
		if _, isBool := v.(bool); !isBool {
			return httpkit.NewHandlerError(400, "invalid_bool_field", "字段 "+field+" 必须是布尔值",
				model.NoteParams{"field": field})
		}
	}
	return nil
}

// requireBoolFields 保留旧写回入口，供尚未迁移的 handler 使用。
func requireBoolFields(w http.ResponseWriter, body RequestBody, fields ...string) bool {
	if err := boolFieldsError(body, fields...); err != nil {
		httpkit.WriteHandlerError(w, err)
		return false
	}
	return true
}
