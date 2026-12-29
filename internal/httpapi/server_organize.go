package httpapi

// 自动整理：预览（只读）、执行（任务化）、以及入库账本的查询与撤销。

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"net/http"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// organizeCfg 读当前配置并把请求体里的 organize 表单覆盖合并进去。
// 请求体覆盖只在这里解析，业务层拿到的仍是完整配置快照。
func organizeCfg(body RequestBody) map[string]any {
	cfg := store.LoadConfig()
	if len(body) == 0 {
		return cfg
	}
	raw, ok := body["organize"].(map[string]any)
	if !ok || len(raw) == 0 {
		return cfg
	}
	patch := store.SanitizeConfigPatch(map[string]any{"organize": raw})
	po, ok := patch["organize"].(map[string]any)
	if !ok || len(po) == 0 {
		return cfg
	}
	base := map[string]any{}
	if cur, ok := cfg["organize"].(map[string]any); ok {
		for k, v := range cur {
			base[k] = v
		}
	}
	cfg["organize"] = store.MergeObj(base, po)
	return cfg
}

type organizePreviewResponse struct {
	DryRun    bool                           `json:"dry_run"`
	Inbox     string                         `json:"inbox"`
	Root      string                         `json:"root"`
	Template  string                         `json:"template"`
	Overwrite string                         `json:"overwrite"`
	Items     []app.OrganizePreviewItem      `json:"items"`
	Summary   app.OrganizePreviewSummaryView `json:"summary"`
	Warnings  []string                       `json:"warnings"`
}

type organizeRunResponse struct {
	OK           bool              `json:"ok"`
	Job          model.JobSnapshot `json:"job"`
	DeleteSource bool              `json:"delete_source"`
}

type organizeTagsResponse struct {
	OK        bool   `json:"ok"`
	Src       string `json:"src"`
	InLibrary bool   `json:"in_library"`
	Written   bool   `json:"written"`
	// Partial 表示音频标签已写盘，但租约失效导致曲库索引未保存。
	Partial bool   `json:"partial,omitempty"`
	Aborted string `json:"aborted,omitempty"`
}

type organizeTagsBatchResponse struct {
	OK         bool                            `json:"ok"`
	Canceled   bool                            `json:"canceled,omitempty"`
	Updated    int                             `json:"updated"`
	Failed     int                             `json:"failed"`
	Skipped    int                             `json:"skipped,omitempty"`
	Errors     []string                        `json:"errors"`
	ErrorItems []app.OrganizeTagBatchErrorItem `json:"error_items"`
}

// organizePreviewCache 缓存待整理预览的 Collect 结果：Collect 会遍历待整理目录并逐首
// 读标签，页面重复打开/任务收尾刷新没必要反复扫盘。缓存存未脱敏的 CollectResult，
// 响应时再按当前请求脱敏，因此 key 必须带用户身份与访客标记，避免把管理员路径发给访客。
// 短 TTL 兜底目录内容变化；配置、曲库版本或地区缓存变化会直接换 key。
var (
	organizePreviewCache struct {
		mu  sync.Mutex
		key string
		at  time.Time
		res *organize.CollectResult
	}
	organizePreviewTTL = 5 * time.Second
)

func organizePreviewCacheKey(cfg map[string]any, r *http.Request) string {
	raw, _ := json.Marshal(cfg)
	return fmt.Sprintf("dv=%d|rc=%d|cfg=%s|user=%s|viewer=%t",
		store.DataVersion(), organize.RegionCacheVersion(), core.Md5Hex(raw), etagUser(r), GatewayViewer(r))
}

// invalidateOrganizePreview 清空预览缓存（整理任务启动后调用，避免短时间命中旧规划）。
func invalidateOrganizePreview() {
	organizePreviewCache.mu.Lock()
	organizePreviewCache.key = ""
	organizePreviewCache.res = nil
	organizePreviewCache.mu.Unlock()
}

// collectOrganizePreviewCached 命中未过期的同 key 缓存就直接返回，否则扫盘并写缓存。
func collectOrganizePreviewCached(cfg map[string]any, orgCfg organize.Config, r *http.Request) (*organize.CollectResult, error) {
	cacheKey := organizePreviewCacheKey(cfg, r)
	organizePreviewCache.mu.Lock()
	cached := organizePreviewCache.res
	hit := cached != nil && organizePreviewCache.key == cacheKey &&
		time.Since(organizePreviewCache.at) < organizePreviewTTL
	organizePreviewCache.mu.Unlock()
	if hit {
		return cached, nil
	}
	res, err := organize.Collect(orgCfg, organize.DefaultLimit)
	if err != nil {
		return nil, err
	}
	organizePreviewCache.mu.Lock()
	organizePreviewCache.key = cacheKey
	organizePreviewCache.at = time.Now()
	organizePreviewCache.res = res
	organizePreviewCache.mu.Unlock()
	return res, nil
}

// handleOrganizePreview 只算路径，不碰磁盘。
func (s *Server) handleOrganizePreview(w http.ResponseWriter, r *http.Request) {
	// 预览是纯只读查询，只接受 GET/HEAD；以前允许任意方法读 body 规划，
	// 写方法会被统一审计记成写操作，也放大了不需要的磁盘遍历入口。
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		WriteErrC(w, 405, "method_get_only", "请用 GET", nil)
		return
	}
	cfg := organizeCfg(nil)
	orgCfg := organize.ConfigFrom(cfg)
	// 目录边界通过后先按当前使用用户做 ACL，再枚举「待整理」目录：只读访客
	// 无权时不应触发 Collect 的磁盘遍历、标签读取或规划计算。
	inboxPreview := orgCfg.Inbox
	if inboxPreview != "" && !aclAllows(r, inboxPreview) {
		WriteErrC(w, 403, "organize_dir_access_denied", "当前用户无权访问待整理目录", nil)
		return
	}
	// 把逐文件 ACL 交给收集阶段：过滤在 CUE 剔除和截断前完成，Total、截断
	// 与警告计数才会与可见条目一致，不再把无权子目录的数量带进 summary/warnings。
	orgCfg.Allowed = func(p string) bool { return aclAllows(r, p) }

	res, err := collectOrganizePreviewCached(cfg, orgCfg, r)
	if err != nil {
		if errors.Is(err, organize.ErrBadConfig) {
			WriteErrC(w, 400, "organize_bad_config", "「待整理」或「目标音乐库」目录没设置好：请先填写两个存在的绝对路径", nil)
			return
		}
		// 具体目录单独给参数：detail 是中文诊断，英文界面只剩兜底文案时
		// 用户看不到到底是哪个目录读不了。只读访客不能拿到绝对路径和底层错误。
		inbox := orgCfg.Inbox
		if GatewayViewer(r) {
			WriteErrC(w, 500, "organize_preview_failed", "整理预览失败", model.NoteParams{"dir": viewerPath(r, inbox)})
			return
		}
		WriteErrC(w, 500, "organize_preview_failed", "整理预览失败："+err.Error(), model.NoteParams{"dir": inbox, "detail": err.Error()})
		return
	}

	items := app.OrganizePreviewItems(res.Items, nil)
	summary := app.OrganizePreviewSummary(res)
	items = maskOrganizePreviewItems(r, items)

	warnings := maskOrganizePreviewWarnings(r, res, res.Warnings)
	WriteJSON(w, 200, organizePreviewResponse{
		DryRun: true, Inbox: viewerPath(r, res.Inbox), Root: viewerPath(r, res.Root),
		Template: res.Template, Overwrite: res.Overwrite, Items: items, Summary: summary, Warnings: warnings,
	})
}

// handleOrganizeStyle 返回内置命名风格，并从曲库现有路径反推当前库的形状。
// 反推用的是已经收进库的曲目，不含待整理目录，避免把「还没整理的」当成库的形状。
func (s *Server) handleOrganizeStyle(w http.ResponseWriter, r *http.Request) {
	if !requireGetOnly(w, r) {
		return
	}
	// 纯只读：只读配置和曲库路径反推库形状，不写任何东西，前端也用 GET 拉取。
	// 不要给它加 RequireWrite——那会让设置页的「命名风格」下拉直接 405。
	out := app.OrganizeStyle()
	out.Root = viewerPath(r, out.Root)
	WriteJSON(w, 200, out)
}

// maskOrganizePreviewWarnings 按访客口径脱敏预览警告，路径来源覆盖待整理/目标根与条目。
func maskOrganizePreviewWarnings(r *http.Request, res *organize.CollectResult, warnings []string) []string {
	if warnings == nil {
		warnings = []string{}
	}
	if !GatewayViewer(r) {
		return warnings
	}
	hints := []string{res.Inbox, res.Root}
	for _, it := range res.Items {
		hints = append(hints, it.Src, it.Dst, it.DstDir)
	}
	masked := make([]string, len(warnings))
	for i, warning := range warnings {
		masked[i] = maskViewerNoteText(r, warning, hints...)
	}
	return masked
}

// maskOrganizePreviewItems 返回只读访客脱敏后的副本：绝对路径换成文件名/目录名，
// 备注与受阻原因里的绝对路径一并脱敏；规划结果本身照常可见。
func maskOrganizePreviewItems(r *http.Request, items []app.OrganizePreviewItem) []app.OrganizePreviewItem {
	if !GatewayViewer(r) {
		return items
	}
	out := make([]app.OrganizePreviewItem, len(items))
	copy(out, items)
	for i := range out {
		orig := items[i]
		hints := []string{orig.Src, orig.Dst, orig.Dir}
		out[i].Src = viewerPath(r, orig.Src)
		out[i].Dst = viewerPath(r, orig.Dst)
		out[i].Dir = viewerPath(r, orig.Dir)
		out[i].Reason = maskViewerNoteText(r, orig.Reason, hints...)
		out[i].DirHint = maskViewerNoteText(r, orig.DirHint, hints...)
		out[i].Reused = maskViewerNoteText(r, orig.Reused, hints...)
		if len(orig.Notes) > 0 {
			out[i].Notes = make([]string, len(orig.Notes))
			for j, note := range orig.Notes {
				out[i].Notes[j] = maskViewerNoteText(r, note, hints...)
			}
		}
	}
	return out
}

// storedOrganizeDeleteSource 读取设置里保存的「整理成功后删除源文件」开关。
// 缺省为 false（与设置文案「默认关闭」一致），缺失时宁可保留源文件。
func storedOrganizeDeleteSource() bool {
	return organize.ConfigFrom(store.LoadConfig()).DeleteSource
}

// organizeRun 真正执行一次整理（任务化，可看进度）。
func (s *Server) organizeRun(r *http.Request) (httpkit.Response, error) {
	if err := requireWriteError(r); err != nil {
		return httpkit.Response{}, err
	}
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	if err := boolFieldsError(body, "delete_source"); err != nil {
		return httpkit.Response{}, err
	}
	// 请求没带 delete_source 时沿用已保存的整理开关；以前默认 true 会绕过用户
	// 设置的「整理成功后保留源文件」。只有显式传了布尔值才覆盖。
	deleteSource := storedOrganizeDeleteSource()
	if v, ok := body["delete_source"].(bool); ok {
		deleteSource = v
	}
	// 表单里的整理配置随任务一起提交：任务在后台重新读到的仍是同一份目录/模板，
	// 不会再出现「预览按新表单、执行按旧配置」的两套口径。
	var override json.RawMessage
	if raw, ok := body["organize"].(map[string]any); ok {
		if po, ok := store.SanitizeConfigPatch(map[string]any{"organize": raw})["organize"].(map[string]any); ok {
			if encoded, err := json.Marshal(po); err == nil {
				override = encoded
			}
		}
	}
	invalidateOrganizePreview()
	job := s.manager().StartOrganize(deleteSource, core.Str(body["title"]), override)
	if job == nil {
		return httpkit.Response{}, httpkit.NewHandlerError(409, "organize_busy", "已有扫描或全自动任务在进行，请等它结束后再整理", nil)
	}
	// 直接回一份任务快照：前端拿到就能开始跟随进度，不用再猜 id 去列表里找。
	return httpkit.Response{Body: organizeRunResponse{OK: true, Job: job.Snapshot(), DeleteSource: deleteSource}}, nil
}

// handleOrganizeTags 修改单个文件的文本标签。
// 允许两种来源：①「待整理」目录里的文件——改完前端重新预览，目标路径会按新标签重算；
// ②本应用刚刚放进库里、账本里还有记录的曲目——「最近入库」工作台里改标签用。
// 第二种按账本目标路径白名单比对，不接受任意路径，避免变成「认证用户可写库内任意文件」。
// rejectOrganizeBusy 在整理任务执行期间挡住改标签：整理会移动/改名文件，
// 而改标签是原地换文件，并发下会写回旧路径或覆盖刚落位的新文件。
func (s *Server) rejectOrganizeBusy(w http.ResponseWriter) bool {
	if err := s.organizeBusyError(); err != nil {
		httpkit.WriteHandlerError(w, err)
		return true
	}
	return false
}

// organizeBusyError 是「整理/全自动任务进行中」判定的返回值式内核。
func (s *Server) organizeBusyError() *httpkit.HandlerError {
	if s.manager().ActiveByKind("organize") != nil || s.manager().ActiveByKind("auto") != nil {
		return httpkit.NewHandlerError(http.StatusConflict, "organize_busy", "整理或全自动整理任务进行中，请等它结束后再试", nil)
	}
	return nil
}

func (s *Server) organizeTags(r *http.Request) (httpkit.Response, error) {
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
	src := strings.TrimSpace(core.Str(body["src"]))
	if src == "" {
		return httpkit.Response{}, httpkit.NewHandlerError(400, "missing_src_path", "缺少文件路径", nil)
	}
	updates := map[string]string{}
	for _, k := range []string{"title", "artist", "album", "album_artist", "year", "track", "disc", "genre"} {
		if v, ok := body[k]; ok {
			updates[k] = strings.TrimSpace(core.Str(v))
		}
	}
	cfg := store.LoadConfig()
	if err := manualWriteLeaseError(token); err != nil {
		return httpkit.Response{}, err
	}
	res, fail := app.ApplyOrganizeTag(app.OrganizeTagCommand{
		Src: src, Updates: updates, Inbox: organize.ConfigFrom(cfg).Inbox,
		SyncIndex: func() error { return syncLibraryIndexAfterOrganizeTagsWithRepo(src, cfg, s.repo()) },
		Alive:     manualWriteAlive(false, token),
	})
	if fail != nil {
		return httpkit.Response{}, httpkit.NewHandlerError(statusOfTagFail(fail), fail.Code, fail.Msg, fail.Params)
	}
	invalidateOrganizePreview()
	return httpkit.Response{Body: organizeTagsResponse{
		OK: !res.Partial, Src: viewerPath(r, src), InLibrary: res.InLibrary,
		Written: res.Written, Partial: res.Partial, Aborted: res.Aborted,
	}}, nil
}

// syncLibraryIndexAfterOrganizeTags 按文件当前标签重建该曲目的索引记录。
// 走和单曲复检同一条读取口径，避免只改 title 却把 album/artist 留在旧值；
// 专辑名/专辑艺人变化时再按扫描口径整组重算 album_id，并迁移专辑元数据。
func syncLibraryIndexAfterOrganizeTagsWithRepo(src string, cfg map[string]any, repo library.TrackRepository) error {
	var cur model.Track
	found := false
	srcClean := filepath.Clean(src)
	repo.Each(func(t model.Track) {
		if !found && filepath.Clean(t.Path) == srcClean {
			cur, found = t.Clone(), true
		}
	})
	if !found {
		// 账本命中但曲库索引里没有（文件刚移入、还没扫描）：没有可同步的记录。
		return nil
	}
	fresh := jobs.RecheckTrack(cur, cur.LrcPath, lyricRuntimeConfig(cfg))
	freshObj := fresh.Obj()
	reid := recomputeAlbumIDsForRecs(collectTracksForRecompute(repo, []map[string]any{freshObj}), []map[string]any{freshObj})
	fresh = model.TrackFromObj(freshObj)
	if err := repo.SaveTracks([]model.Track{fresh}, []model.Track{cur}); err != nil {
		return err
	}
	if len(reid) > 0 {
		migrateAlbumMetaAfterReidWithRepo(repo, reid, fresh.Album, fresh.AlbumArtist != cur.AlbumArtist, []model.Track{fresh})
	}
	return nil
}

const maxOrganizeTagBatch = app.MaxOrganizeTagBatch

func (s *Server) organizeTagsBatch(r *http.Request) (httpkit.Response, error) {
	if err := requireWriteError(r); err != nil {
		return httpkit.Response{}, err
	}
	token, err := s.beginManualWriteError(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	defer jobs.ReleaseScanSlot("manual-write", token)
	body, err := readBodyLimit(r, MaxCoverBodyBytes)
	if err != nil {
		return httpkit.Response{}, err
	}
	inbox, srcs, fail := app.OrganizeTagBatchList(body["srcs"])
	if fail != nil {
		return httpkit.Response{}, httpkit.NewHandlerError(statusOfTagFail(fail), fail.Code, fail.Msg, fail.Params)
	}
	tb, fail := app.OrganizeTagBatchFrom(app.OrganizeTagBatchInput{
		Artist: core.Str(body["artist"]), AlbumArtist: core.Str(body["album_artist"]),
		Album: core.Str(body["album"]), Year: core.Str(body["year"]),
		Disc: core.Str(body["disc"]), Genre: core.Str(body["genre"]),
		CoverData: core.Str(body["cover_data"]),
	})
	if fail != nil {
		return httpkit.Response{}, httpkit.NewHandlerError(statusOfTagFail(fail), fail.Code, fail.Msg, fail.Params)
	}
	if err := manualWriteLeaseError(token); err != nil {
		return httpkit.Response{}, err
	}
	res, fail := app.ApplyOrganizeTagBatch(r.Context(), inbox, srcs, tb, manualWriteAlive(false, token))
	if fail != nil {
		return httpkit.Response{}, httpkit.NewHandlerError(statusOfTagFail(fail), fail.Code, fail.Msg, fail.Params)
	}
	invalidateOrganizePreview()
	return httpkit.Response{Body: organizeTagsBatchResponse{
		OK: res.Failed == 0 && !res.Canceled, Canceled: res.Canceled, Updated: res.Updated, Failed: res.Failed,
		Skipped: res.Skipped, Errors: res.Errors, ErrorItems: res.Items,
	}}, nil
}

func statusOfTagFail(fail *app.TagEditFail) int {
	if fail.Status > 0 {
		return fail.Status
	}
	return 500
}

// intakeTagTarget 判断路径是不是本应用入库过、还没结案的曲目目标。
// 只认账本里的 dst：文件后来被用户自己挪走、账本没跟着走的，一律不认。
func intakeTagTarget(p string) bool { return app.IntakeTagTarget(p) }

// outcomeResponse 把执行结果里的说明同时给出中文兜底和稳定 code；
// 多条说明按顺序放在 note_parts，单条仍保留 note_code/note_params 便于旧前端。
func outcomeResponse(out organize.Outcome) app.OutcomeReply { return app.OutcomeResponse(out) }

// registerOrganizeRoutes routes: 自动整理预览/执行与整理相关标签。
func (s *Server) registerOrganizeRoutes(mux *http.ServeMux) {
	// 自动整理预览：只算路径，不碰文件（P1）。
	// 放在 /api/tracks 之前注册，和曲库读接口归在一起。
	mux.HandleFunc("/api/organize/preview", RequireAuth(s.handleOrganizePreview))
	// 执行整理与入库账本。执行是任务化的，前端拿 job_id 看进度；
	// 账本只读，撤销是唯一的写操作。
	mux.HandleFunc("/api/organize/run", RequireAuth(httpkit.Handle(s.organizeRun)))
	mux.HandleFunc("/api/organize/one", RequireAuth(httpkit.Handle(s.organizeOne)))
	mux.HandleFunc("/api/organize/tags", RequireAuth(httpkit.Handle(s.organizeTags)))
	mux.HandleFunc("/api/organize/tags/batch", RequireAuth(httpkit.Handle(s.organizeTagsBatch)))
	mux.HandleFunc("/api/organize/style", RequireAuth(s.handleOrganizeStyle))
}
