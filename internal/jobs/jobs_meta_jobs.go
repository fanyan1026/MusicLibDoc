package jobs

// 匹配类任务：专辑详情解析、候选检索、歌手别名、版本与专辑预览、校验。
import (
	"fmt"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/match"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

// ---------------- 联网核对 ----------------

// StartResolve 把「自动匹配专辑」从同步接口改为后台任务。
// 原先 /api/albums/resolve 在单次 HTTP 请求里串行访问外部平台，专辑多时
// 必然超过飞牛网关/反代的超时（504），前端拿到的不是 JSON 而是网关错误页。
// 这里改为秒回任务 ID，长耗时操作放后台队列，前端轮询进度。
// resolveLiveItem 把匹配结果压成前端卡片需要的字段。完整 meta 里还有
// songs/songs_meta/alternatives 等大字段，不能塞进每秒轮询的任务快照。
func resolveLiveItem(albumID string, meta model.Album) model.LiveItem {
	songs := 0
	switch v := meta.Extra["songs"].(type) {
	case []interface{}:
		songs = len(v)
	case []map[string]any:
		songs = len(v)
	}
	state := core.Str(meta.Extra["state"])
	if state == "" {
		state = "auto"
	}
	return model.LiveItem{
		AlbumID:      albumID,
		Name:         meta.Name,
		State:        state,
		Source:       meta.Source,
		PlatformID:   meta.PlatformID,
		Year:         float64(meta.Year),
		TracksTotal:  core.NumOr(meta.Extra["tracks_total"], 0),
		SongsTotal:   songs,
		Manual:       meta.Manual,
		Ambiguous:    meta.Extra["ambiguous"] == true,
		VersionCount: core.NumOr(meta.Extra["version_count"], 0),
		VersionDiff:  core.NumOr(meta.Extra["version_diff"], 0),
	}
}

func (m *Manager) StartResolve(req ResolveRequest, title string) *Job {
	j := m.newJobEx(core.OrDefault(title, "自动匹配专辑"), "resolve", true, func(j *Job) {
		j.Request = req.rawRequest()
	})
	ids := req.AlbumIDs
	force := req.Force
	return m.submitTask(j, metaJobQueueCap, resolveTask{ids: ids, force: force})
}

// metaJobQueueCap 是匹配/检索/核对类元数据任务的入队上限（运行 + 排队）：
// 候选检索、专辑版本、专辑预览、专辑匹配、歌词核对、歌手别名查询。重复刷新
// 页面就能把同类任务堆成几十个，闸门必须和入队在同一把锁里判，所以走
// submit 的 cap 参数。
const metaJobQueueCap = 8

// StartCandidates 把「单曲多源检索候选」从同步接口改为后台任务。
// 原先 /api/candidates 在一次请求里串行检索三个平台、再逐条拉歌词正文，
// 候选多时会被飞牛网关超时掐断（504）。任务化后接口秒回，网络请求绑定
// 任务 ctx，可取消、不占网关连接。
func (m *Manager) StartCandidates(req CandidatesRequest, title string) *Job {
	j := m.NewJob(core.OrDefault(title, "检索歌词候选"), "candidates")
	return m.submitTask(j, metaJobQueueCap, candidatesTask{req: req})
}

// StartArtistAliases 把「联网查询歌手别名」任务化：该查询对最多 300 位歌手
// 逐个访问网易云搜索、总预算 120 秒，在 HTTP 请求里同步跑必然被飞牛网关
// 判 504。改为后台任务后接口秒回，结果放 summary，取消可中断在途请求。
func (m *Manager) StartArtistAliases() *Job {
	j := m.NewJob("联网查询歌手别名", "artist_aliases")
	return m.submitTask(j, metaJobQueueCap, artistAliasesTask{})
}

// StartAlbumVersions 把「专辑版本查询」任务化：albumVersionsPy 串行搜索多个
// 平台并拉专辑详情，平台慢时同样会触发网关 504。
func (m *Manager) StartAlbumVersions(req AlbumVersionsRequest, title string) *Job {
	j := m.NewJob(core.OrDefault(title, "查询专辑版本"), "album_versions")
	return m.submitTask(j, metaJobQueueCap, albumVersionsTask{req: req})
}

// StartAlbumPreview 把「整张专辑下载预览」任务化：逐首检索平台歌词并生成
// 差异，曲目多时同步请求会超时。
func (m *Manager) StartAlbumPreview(req AlbumPreviewRequest, title string) *Job {
	j := m.NewJob(core.OrDefault(title, "生成整张专辑预览"), "album_preview")
	albumID := req.AlbumID
	forceAll := req.ForceAll
	return m.submitTask(j, metaJobQueueCap, albumPreviewTask{m: m, albumID: albumID, forceAll: forceAll})
}

// verifyRun 是一次歌词核对的执行状态：目标列表、计数与待保存批次。
type verifyRun struct {
	j                *Job
	albumIDs         []string
	ids              []string
	hadIDs           bool
	targets          []string
	skipInstrumental bool
	rt               *provider.Runtime
	full             bool

	good, warn, wrong, unknown int
	reused, skippedOld         int
	skippedNoLRC, saveFailed   int

	pending     []model.Track
	pendingBase []model.Track
}

func (m *Manager) StartVerify(req VerifyRequest, title string) *Job {
	j := m.NewJob(core.OrDefault(title, "核对歌词内容"), "verify")
	r := &verifyRun{j: j,
		albumIDs: req.AlbumIDs,
		ids:      req.IDs,
		hadIDs:   req.HasIDs,
		full:     req.Full,
	}
	return m.submitTask(j, metaJobQueueCap, r)
}

// Run 实现 jobruntime.Task，核对逻辑仍由 verifyRun.run 承载。
func (r *verifyRun) Run(*Job) { r.run() }

// run 定目标 → 取配置 → 逐首核对 → 落盘 → 汇总。
func (r *verifyRun) run() {
	if !r.resolveTargets() {
		return
	}
	r.j.SetTotal(len(r.targets))
	snap, rt := jobConfig(r.j)
	r.skipInstrumental = snap.VerifySkipInstrumental
	r.rt = rt
	// 核对结论也只批量落盘一次；取消时先保存已经核对完的曲目。
	defer r.flushPending()
	for i, id := range r.targets {
		if r.j.stopRequested() {
			r.flushPending()
			r.summarize(true)
			if r.saveFailed > 0 {
				r.markSaveFailed()
				return
			}
			r.j.SetStatus("cancelled")
			return
		}
		r.verifyOne(i, id)
	}
	r.finish()
}

// resolveTargets 依据入参定核对范围：显式专辑/显式曲目为空都直接报错，不回退全库。
func (r *verifyRun) resolveTargets() bool {
	targets := r.ids
	scopeByAlbum := len(r.albumIDs) > 0
	if scopeByAlbum {
		targets = append([]string{}, idsInAlbums(r.j.tracks(), r.albumIDs)...)
		if len(targets) == 0 {
			// 与下载一致：显式给了专辑却找不到曲目，直接报错，不回退全库。
			r.j.SetStageC("失败", "选中的专辑没有曲目，已停止，不会回退全库", "selection_album_empty", nil)
			r.j.SetSummary(model.NoteParams{"error": "album_ids 没有对应曲目", "album_ids": r.albumIDs})
			r.j.SetStatus("error")
			return false
		}
	}
	if len(targets) == 0 && r.hadIDs {
		r.j.SetStageC("失败", "勾选的曲目已经不在曲库，已停止，不会回退全库", "selection_tracks_missing", nil)
		r.j.SetSummary(model.NoteParams{"error": "ids 没有对应曲目"})
		r.j.SetStatus("error")
		return false
	}
	if len(targets) == 0 && !scopeByAlbum {
		r.j.tracks().Each(func(t model.Track) {
			if t.LrcPath != "" {
				targets = append(targets, t.ID)
			}
		})
	}
	r.targets = targets
	return true
}

// verifyOne 核对一首：缺记录/无歌词/纯音乐/可复用结论都跳过，其余走 checkTrack。
func (r *verifyRun) verifyOne(i int, id string) {
	track, found := r.j.tracks().GetTrack(id)
	if !found {
		r.j.Tick(i+1, id)
		return
	}
	name := track.Name
	// 核对只处理有 .lrc 的曲目；没有歌词直接跳过，不产生 unknown 洪水。
	if track.LrcPath == "" {
		r.skippedNoLRC++
		r.j.Tick(i+1, name)
		return
	}
	// 纯音乐不参与联网核对（与 1.8.38 一致）
	if track.Instrumental {
		r.skippedOld++
		r.j.Tick(i+1, name)
		return
	}
	// 增量：歌词没改、规则版本相同、上次已有结论 → 直接跳过
	if !r.full && track.Verify != nil && verifyReusable(track, r.j.Logf) {
		// 复用上轮结论：算「跳过」，不能累加 ok/warn/wrong，
		// 否则 this_run 会把没发起网络核对的曲目也算进去。
		r.reused++
		r.skippedOld++
		r.j.Tick(i+1, name)
		return
	}
	r.j.Tick(i+1, name)
	// base 必须在 checkTrack 之前取：识别出的 instrumental 会写回 track，
	// 先克隆会把这条结论丢掉，三方合并时又按「任务没改这个字段」回退库里的旧值。
	base := track.Clone()
	res := checkTrackWithRepo(track, r.skipInstrumental, r.rt, 5, 2, 0.3, 0.55, r.j.tracks())
	if res.Instrumental {
		track.Instrumental = true
		if core.Str(track.Extra["instrumental_by"]) == "" {
			track.SetExtra("instrumental_by", "平台占位歌词")
		}
	}
	track = r.applyResult(track, res)
	r.pending = append(r.pending, track)
	r.pendingBase = append(r.pendingBase, base)
	if detail := res.Detail; i%5 == 0 && detail != "" {
		r.j.LogP("info", name+"："+detail, "verify_item", model.NoteParams{"name": name, "detail": detail})
	}
}

// verifyReusable 判断上次结论能否直接复用（歌词没改且规则版本一致）。
func verifyReusable(track model.Track, logf ...fix.LogFunc) bool {
	v := track.Verify
	if v == nil {
		return false
	}
	curSig := fix.FileSig(track.LrcPath, logf...)
	if curSig == "" || !scan.SameSig(v.Sig, curSig) || v.Rules != scan.RulesVer {
		return false
	}
	st := v.Status
	return st == "ok" || st == "warn" || st == "wrong" || st == "unknown"
}

// applyResult 累计状态并把结论写回记录的问题列表与 verify 字段。
func (r *verifyRun) applyResult(track model.Track, res VerifyResult) model.Track {
	status := res.Status
	switch status {
	case "wrong":
		r.wrong++
	case "warn":
		r.warn++
	case "ok":
		r.good++
	default:
		r.unknown++
	}
	detail := res.Detail
	out := track.Clone()
	scan.DropIssue(&out, "lrc_wrong")
	if status == "wrong" || status == "warn" {
		level := "high"
		if status == "warn" {
			level = "medium"
		}
		scan.AddIssue(&out, "lrc_wrong", level, detail, "replace_lyric",
			model.NoteParams{"reason": "content", "sim": mathRound(res.Sim, 3),
				"source": res.Source})
	} else {
		scan.RecomputeStatus(&out)
	}
	out.Verify = model.NewTrackVerify(status, mathRound(res.Sim, 3), res.Source, detail,
		time.Now().Unix(), scan.RulesVer, fix.FileSig(track.LrcPath, r.j.Logf))
	return out
}

// flushPending 批量落盘；失败按首数计 saveFailed。
func (r *verifyRun) flushPending() {
	if len(r.pending) == 0 {
		return
	}
	if err := saveTracks(r.j.tracks(), r.pending, r.pendingBase); err != nil {
		r.saveFailed += len(r.pending)
		r.j.LogP("error", fmt.Sprintf("核对结果：%d 首曲库保存失败：%s", len(r.pending), err.Error()),
			"verify_save_failed", model.NoteParams{"n": len(r.pending), "detail": err.Error()})
	}
	r.pending = nil
	r.pendingBase = nil
}

// finish 落盘后写完成汇总；有结论未保存时明确报失败，不能标成 done。
func (r *verifyRun) finish() {
	r.flushPending()
	r.summarize(false)
	if r.saveFailed > 0 {
		r.markSaveFailed()
		return
	}
	checked := r.good + r.warn + r.wrong
	r.j.SetStageC("完成", fmt.Sprintf("已核对 %d（通过 %d，建议人工确认 %d，疑似错配 %d），未核对 %d，无歌词跳过 %d",
		checked, r.good, r.warn, r.wrong, r.unknown, r.skippedNoLRC), "lyrics_verify_done",
		model.NoteParams{"checked": checked, "good": r.good, "warn": r.warn, "wrong": r.wrong, "unknown": r.unknown, "skipped": r.skippedNoLRC})
	r.j.SetStatus("done")
}

// markSaveFailed 把写库失败标成任务失败；取消前已核对完但未能落盘的结论同理。
func (r *verifyRun) markSaveFailed() {
	r.j.SetStageC("失败", fmt.Sprintf("核对结果有 %d 首曲库保存失败", r.saveFailed),
		"verify_save_failed", model.NoteParams{"n": r.saveFailed})
	r.j.SetStatus("error")
}

func (r *verifyRun) summarize(cancelled bool) {
	s := model.NoteParams{"ok": r.good, "warn": r.warn, "wrong": r.wrong, "unknown": r.unknown,
		"checked": r.good + r.warn + r.wrong, "this_run": r.good + r.warn + r.wrong + r.unknown,
		"count": r.wrong, "skipped": r.skippedOld,
		"reused":        r.reused,
		"skipped_count": r.skippedOld, "skipped_no_lrc": r.skippedNoLRC, "save_failed": r.saveFailed,
	}
	if cancelled {
		s["cancelled"] = true
	}
	r.j.SetSummary(s)
}

// TrackIDsInAlbum 取该专辑下所有曲目 id，用于整张补歌词等任务。
func (m *Manager) TrackIDsInAlbum(albumID string) []string {
	var ids []string
	m.repo().Each(func(t model.Track) {
		if t.AlbumID == albumID {
			ids = append(ids, t.ID)
		}
	})
	return ids
}

type resolveTask struct {
	ids   []string
	force bool
}

func (t resolveTask) Run(j *Job) { t.run(j) }

func (t resolveTask) run(ctx TaskContext) {
	ids, force := t.ids, t.force
	_, rt := jobConfigForTask(ctx)
	// SetTotal 必须放在 resolveAlbumsEx 之前，否则整个运行期间前端看到的 total=0，
	// jobPct(j) = progress/0 永远是 0%，进度条不显示百分比。
	ctx.SetTotal(len(ids))
	ctx.TickC(0, "准备匹配平台专辑…", "lyrics_album_match_start", nil)
	matched, failed, failedItems := albummeta.ResolveAlbumsEx(rt, ids, force,
		func(done, total int) {
			ctx.TickC(done, fmt.Sprintf("正在匹配平台专辑（%d/%d）", done, total),
				"lyrics_album_match_progress", model.NoteParams{"done": done, "total": total})
		},
		func() bool { return ctx.StopRequested() },
		func(albumID string, meta model.Album) {
			ctx.AddLiveItem(resolveLiveItem(albumID, meta))
		})
	ctx.Tick(len(ids), "")
	if ctx.StopRequested() {
		ctx.SetSummary(model.NoteParams{"matched": len(matched), "failed": len(failed), "cancelled": true})
		ctx.LogC("info", "任务已取消，已匹配的专辑已保存", "resolve_cancelled")
		ctx.SetStatus("cancelled")
		return
	}
	ctx.LogP("info", fmt.Sprintf("专辑匹配：成功 %d 张，未匹配 %d 张", len(matched), len(failed)),
		"resolve_result", model.NoteParams{"ok": len(matched), "bad": len(failed)})
	ctx.SetSummary(model.NoteParams{"matched": len(matched), "failed": len(failed),
		"items": matched, "failed_detail": failed, "failed_detail_items": failedItems})
	ctx.SetStatus("done")
}

type candidatesTask struct {
	req CandidatesRequest
}

func (t candidatesTask) Run(j *Job) { t.run(j) }

func (t candidatesTask) run(ctx TaskContext) {
	req := t.req
	_, rt := jobConfigForTask(ctx)
	res, err := albummeta.CandidatesPayload(rt, albummeta.CandidateQuery{
		TrackID: req.TrackID, Title: req.Title, Artist: req.Artist, Album: req.Album, Sources: req.Sources,
	})
	if err != nil {
		params := core.DetailParams(err)
		ctx.SetStageC("失败", err.Error(), "candidates_error", params)
		ctx.SetSummary(model.NoteParams{"error": err.Error(), "error_code": "candidates_error", "error_params": params})
		ctx.LogP("error", err.Error(), "candidates_error", params)
		ctx.SetStatus("error")
		return
	}
	n := 0
	if arr, ok := res["candidates"].([]interface{}); ok {
		n = len(arr)
	}
	ctx.SetTotal(n)
	ctx.Tick(n, "")
	ctx.SetSummary(res)
	ctx.SetStatus("done")
}

type artistAliasesTask struct{}

func (t artistAliasesTask) Run(j *Job) { t.run(j) }

func (t artistAliasesTask) run(ctx TaskContext) {
	_, rt := jobConfigForTask(ctx)
	ctx.SetStage("查询", "正在逐个查询网易云歌手别名…")
	res := match.SuggestOnlineArtistAliasesWithCfg(rt, ctx.Context())
	if ctx.StopRequested() {
		ctx.SetStatus("cancelled")
		return
	}
	ctx.SetTotal(int(core.NumOr(res["requested"], 0)))
	ctx.Tick(int(core.NumOr(res["checked"], 0)), "")
	ctx.SetSummary(res)
	ctx.SetStatus("done")
}

type albumVersionsTask struct {
	req AlbumVersionsRequest
}

func (t albumVersionsTask) Run(j *Job) { t.run(j) }

func (t albumVersionsTask) run(ctx TaskContext) {
	req := t.req
	_, rt := jobConfigForTask(ctx)
	res := albummeta.AlbumVersionsForAPI(rt, req.AlbumID, req.AlbumName,
		req.Artist, req.Platforms)
	ctx.SetSummary(res)
	ctx.SetStatus("done")
}

type albumPreviewTask struct {
	m        *Manager
	albumID  string
	forceAll bool
}

func (t albumPreviewTask) Run(j *Job) {
	m, albumID, forceAll := t.m, t.albumID, t.forceAll
	_, rt := jobConfig(j)
	res, err := previewAlbumDownloadWithRepo(rt, albumID, forceAll, m.repo())
	if err != nil {
		params := core.DetailParams(err)
		j.SetStageC("失败", err.Error(), "album_preview_error", params)
		j.SetSummary(model.NoteParams{"error": err.Error(), "error_code": "album_preview_error", "error_params": params})
		j.LogP("error", err.Error(), "album_preview_error", params)
		j.SetStatus("error")
		return
	}
	j.SetTotal(res.Tracks)
	j.Tick(res.Tracks, "")
	j.SetSummary(previewSummary(res))
	j.SetStatus("done")
}
