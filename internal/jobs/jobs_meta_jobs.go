package jobs

// 匹配类任务：专辑详情解析、候选检索、歌手别名、版本与专辑预览、校验。
import (
	"fmt"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/match"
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
func resolveLiveItem(albumID string, meta core.Obj) core.Obj {
	songs := 0
	switch v := meta["songs"].(type) {
	case []interface{}:
		songs = len(v)
	case []core.Obj:
		songs = len(v)
	}
	state := core.Str(meta["state"])
	if state == "" {
		state = "auto"
	}
	return core.Obj{
		"album_id":      albumID,
		"name":          core.Str(meta["name"]),
		"state":         state,
		"source":        core.Str(meta["source"]),
		"platform_id":   core.Str(meta["id"]),
		"year":          core.NumOr(meta["year"], 0),
		"tracks_total":  core.NumOr(meta["tracks_total"], 0),
		"songs_total":   songs,
		"manual":        meta["manual"] == true,
		"ambiguous":     meta["ambiguous"] == true,
		"version_count": core.NumOr(meta["version_count"], 0),
		"version_diff":  core.NumOr(meta["version_diff"], 0),
	}
}

func (m *Manager) StartResolve(req core.Obj, title string) *Job {
	j := m.NewJob(core.OrDefault(title, "自动匹配专辑"), "resolve")
	j.Request = core.CloneObj(req)
	ids := parseStringList(req["album_ids"])
	force, _ := req["force"].(bool)
	return m.submit(j, metaJobQueueCap, func(j *Job) {
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		// SetTotal 必须放在 resolveAlbumsEx 之前，否则整个运行期间前端看到的 total=0，
		// jobPct(j) = progress/0 永远是 0%，进度条不显示百分比。
		j.SetTotal(len(ids))
		j.TickC(0, "准备匹配平台专辑…", "lyrics_album_match_start", nil)
		matched, failed, failedItems := albummeta.ResolveAlbumsEx(cfg, ids, force,
			func(done, total int) {
				j.TickC(done, fmt.Sprintf("正在匹配平台专辑（%d/%d）", done, total),
					"lyrics_album_match_progress", core.Obj{"done": done, "total": total})
			},
			func() bool { return j.Cancelled() },
			func(albumID string, meta core.Obj) {
				j.AddLiveItem(resolveLiveItem(albumID, meta))
			})
		j.Tick(len(ids), "")
		if j.Cancelled() {
			j.SetSummary(core.Obj{"matched": len(matched), "failed": len(failed), "cancelled": true})
			j.LogC("info", "任务已取消，已匹配的专辑已保存", "resolve_cancelled")
			j.SetStatus("cancelled")
			return
		}
		j.LogP("info", fmt.Sprintf("专辑匹配：成功 %d 张，未匹配 %d 张", len(matched), len(failed)),
			"resolve_result", core.Obj{"ok": len(matched), "bad": len(failed)})
		j.SetSummary(core.Obj{"matched": len(matched), "failed": len(failed),
			"items": matched, "failed_detail": failed, "failed_detail_items": failedItems})
		j.SetStatus("done")
	})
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
func (m *Manager) StartCandidates(req core.Obj, title string) *Job {
	j := m.NewJob(core.OrDefault(title, "检索歌词候选"), "candidates")
	return m.submit(j, metaJobQueueCap, func(j *Job) {
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		res, err := albummeta.CandidatesPayload(cfg, req)
		if err != nil {
			params := core.DetailParams(err)
			j.SetStageC("失败", err.Error(), "candidates_error", params)
			j.SetSummary(core.Obj{"error": err.Error(), "error_code": "candidates_error", "error_params": params})
			j.LogP("error", err.Error(), "candidates_error", params)
			j.SetStatus("error")
			return
		}
		n := 0
		if arr, ok := res["candidates"].([]interface{}); ok {
			n = len(arr)
		}
		j.SetTotal(n)
		j.Tick(n, "")
		j.SetSummary(res)
		j.SetStatus("done")
	})
}

// StartArtistAliases 把「联网查询歌手别名」任务化：该查询对最多 300 位歌手
// 逐个访问网易云搜索、总预算 120 秒，在 HTTP 请求里同步跑必然被飞牛网关
// 判 504。改为后台任务后接口秒回，结果放 summary，取消可中断在途请求。
func (m *Manager) StartArtistAliases() *Job {
	j := m.NewJob("联网查询歌手别名", "artist_aliases")
	return m.submit(j, metaJobQueueCap, func(j *Job) {
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		j.SetStage("查询", "正在逐个查询网易云歌手别名…")
		res := match.SuggestOnlineArtistAliasesWithCfg(cfg, j.Context())
		if j.Cancelled() {
			j.SetStatus("cancelled")
			return
		}
		j.SetTotal(int(core.NumOr(res["requested"], 0)))
		j.Tick(int(core.NumOr(res["checked"], 0)), "")
		j.SetSummary(res)
		j.SetStatus("done")
	})
}

// StartAlbumVersions 把「专辑版本查询」任务化：albumVersionsPy 串行搜索多个
// 平台并拉专辑详情，平台慢时同样会触发网关 504。
func (m *Manager) StartAlbumVersions(req core.Obj, title string) *Job {
	j := m.NewJob(core.OrDefault(title, "查询专辑版本"), "album_versions")
	return m.submit(j, metaJobQueueCap, func(j *Job) {
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		res := albummeta.AlbumVersionsForAPI(cfg, core.Str(req["album_id"]), core.Str(req["album_name"]),
			core.Str(req["artist"]), core.Str(req["platforms"]))
		j.SetSummary(res)
		j.SetStatus("done")
	})
}

// StartAlbumPreview 把「整张专辑下载预览」任务化：逐首检索平台歌词并生成
// 差异，曲目多时同步请求会超时。
func (m *Manager) StartAlbumPreview(req core.Obj, title string) *Job {
	j := m.NewJob(core.OrDefault(title, "生成整张专辑预览"), "album_preview")
	albumID := core.Str(req["album_id"])
	forceAll, _ := req["force_all"].(bool)
	return m.submit(j, metaJobQueueCap, func(j *Job) {
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		res, err := previewAlbumDownloadWithRepo(cfg, albumID, forceAll, m.repo())
		if err != nil {
			params := core.DetailParams(err)
			j.SetStageC("失败", err.Error(), "album_preview_error", params)
			j.SetSummary(core.Obj{"error": err.Error(), "error_code": "album_preview_error", "error_params": params})
			j.LogP("error", err.Error(), "album_preview_error", params)
			j.SetStatus("error")
			return
		}
		if n, ok := core.NumOr(res["tracks"], 0), true; ok {
			j.SetTotal(int(n))
			j.Tick(int(n), "")
		}
		j.SetSummary(res)
		j.SetStatus("done")
	})
}

// verifyRun 是一次歌词核对的执行状态：目标列表、计数与待保存批次。
type verifyRun struct {
	j        *Job
	req      core.Obj
	albumIDs []string
	ids      []string
	hadIDs   bool
	targets  []string
	cfg      core.Obj
	full     bool

	good, warn, wrong, unknown int
	reused, skippedOld         int
	skippedNoLRC, saveFailed   int

	pending     []core.Obj
	pendingBase []core.Obj
}

func (m *Manager) StartVerify(req core.Obj, title string) *Job {
	j := m.NewJob(core.OrDefault(title, "核对歌词内容"), "verify")
	r := &verifyRun{j: j, req: req,
		albumIDs: parseStringList(req["album_ids"]),
		ids:      parseStringList(req["ids"]),
		hadIDs:   req["ids"] != nil,
	}
	return m.submit(j, metaJobQueueCap, func(j *Job) {
		r.run()
	})
}

// run 定目标 → 取配置 → 逐首核对 → 落盘 → 汇总。
func (r *verifyRun) run() {
	if !r.resolveTargets() {
		return
	}
	r.j.SetTotal(len(r.targets))
	cfg, doneCfg := jobConfig(r.j)
	defer doneCfg()
	r.cfg = cfg
	if b, ok := r.req["full"].(bool); ok {
		r.full = b
	}
	// 核对结论也只批量落盘一次；取消时先保存已经核对完的曲目。
	defer r.flushPending()
	for i, id := range r.targets {
		if r.j.Cancelled() {
			r.flushPending()
			r.summarize(true)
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
			r.j.SetSummary(core.Obj{"error": "album_ids 没有对应曲目", "album_ids": r.albumIDs})
			r.j.SetStatus("error")
			return false
		}
	}
	if len(targets) == 0 && r.hadIDs {
		r.j.SetStageC("失败", "勾选的曲目已经不在曲库，已停止，不会回退全库", "selection_tracks_missing", nil)
		r.j.SetSummary(core.Obj{"error": "ids 没有对应曲目"})
		r.j.SetStatus("error")
		return false
	}
	if len(targets) == 0 && !scopeByAlbum {
		for _, t := range r.j.tracks().List() {
			if core.Str(t["lrc_path"]) != "" {
				targets = append(targets, core.Str(t["id"]))
			}
		}
	}
	r.targets = targets
	return true
}

// verifyOne 核对一首：缺记录/无歌词/纯音乐/可复用结论都跳过，其余走 checkTrack。
func (r *verifyRun) verifyOne(i int, id string) {
	rec := r.j.tracks().Get(id)
	if rec == nil {
		r.j.Tick(i+1, id)
		return
	}
	name := core.Str(rec["name"])
	// 核对只处理有 .lrc 的曲目；没有歌词直接跳过，不产生 unknown 洪水。
	if core.Str(rec["lrc_path"]) == "" {
		r.skippedNoLRC++
		r.j.Tick(i+1, name)
		return
	}
	// 纯音乐不参与联网核对（与 1.8.38 一致）
	if b, ok := rec["instrumental"].(bool); ok && b {
		r.skippedOld++
		r.j.Tick(i+1, name)
		return
	}
	// 增量：歌词没改、规则版本相同、上次已有结论 → 直接跳过
	if b, ok := rec["verify"].(core.Obj); ok && !r.full && verifyReusable(rec, b) {
		// 复用上轮结论：算「跳过」，不能累加 ok/warn/wrong，
		// 否则 this_run 会把没发起网络核对的曲目也算进去。
		r.reused++
		r.skippedOld++
		r.j.Tick(i+1, name)
		return
	}
	r.j.Tick(i+1, name)
	// base 必须在 checkTrack 之前取：识别出的 instrumental 是在 rec 上
	// 原地改的，先 CopyObj 会把这条结论丢掉，三方合并时又按「任务没改
	// 这个字段」回退库里的旧值。
	base := core.CopyObj(rec)
	res := checkTrackWithRepo(rec, r.cfg, 5, 2, 0.3, 0.55, r.j.tracks())
	if b, ok := res["instrumental"].(bool); ok && b {
		rec["instrumental"] = true
		if core.Str(rec["instrumental_by"]) == "" {
			rec["instrumental_by"] = "平台占位歌词"
		}
	}
	r.applyResult(rec, res)
	r.pending = append(r.pending, rec)
	r.pendingBase = append(r.pendingBase, base)
	if detail := core.Str(res["detail"]); i%5 == 0 && detail != "" {
		r.j.LogP("info", name+"："+detail, "verify_item", core.Obj{"name": name, "detail": detail})
	}
}

// verifyReusable 判断上次结论能否直接复用（歌词没改且规则版本一致）。
func verifyReusable(rec, v core.Obj) bool {
	st := core.Str(v["status"])
	if !scan.SameSig(v["sig"], fix.FileSig(core.Str(rec["lrc_path"]))) || core.Str(v["rules"]) != scan.RulesVer {
		return false
	}
	return st == "ok" || st == "warn" || st == "wrong" || st == "unknown"
}

// applyResult 累计状态并把结论写回记录的问题列表与 verify 字段。
func (r *verifyRun) applyResult(rec, res core.Obj) {
	status := core.Str(res["status"])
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
	detail := core.Str(res["detail"])
	scan.DropIssue(rec, "lrc_wrong")
	if status == "wrong" || status == "warn" {
		level := "high"
		if status == "warn" {
			level = "medium"
		}
		scan.AddIssue(rec, "lrc_wrong", level, detail, "replace_lyric",
			core.Obj{"reason": "content", "sim": mathRound(core.NumOr(res["sim"], 0), 3),
				"source": core.Str(res["source"])})
	} else {
		scan.RecomputeStatus(rec)
	}
	rec["verify"] = core.Obj{"status": status, "sim": mathRound(core.NumOr(res["sim"], 0), 3),
		"source": core.Str(res["source"]), "detail": detail, "at": time.Now().Unix(),
		"rules": scan.RulesVer, "sig": fix.FileSig(core.Str(rec["lrc_path"]))}
}

// flushPending 批量落盘；失败按首数计 saveFailed。
func (r *verifyRun) flushPending() {
	if len(r.pending) == 0 {
		return
	}
	if err := r.j.tracks().SaveBatch(r.pending, r.pendingBase); err != nil {
		r.saveFailed += len(r.pending)
		r.j.LogP("error", fmt.Sprintf("核对结果：%d 首曲库保存失败：%s", len(r.pending), err.Error()),
			"verify_save_failed", core.Obj{"n": len(r.pending), "detail": err.Error()})
	}
	r.pending = nil
	r.pendingBase = nil
}

// finish 落盘后写完成汇总。
func (r *verifyRun) finish() {
	r.flushPending()
	r.summarize(false)
	r.j.SetStageC("完成", fmt.Sprintf("相似 %d，偏低 %d，疑似错配 %d，未核对 %d，无歌词跳过 %d",
		r.good, r.warn, r.wrong, r.unknown, r.skippedNoLRC), "lyrics_verify_done",
		core.Obj{"good": r.good, "warn": r.warn, "wrong": r.wrong, "unknown": r.unknown, "skipped": r.skippedNoLRC})
	r.j.SetStatus("done")
}

func (r *verifyRun) summarize(cancelled bool) {
	s := core.Obj{"ok": r.good, "warn": r.warn, "wrong": r.wrong, "unknown": r.unknown,
		"this_run": r.good + r.warn + r.wrong + r.unknown, "count": r.wrong, "skipped": r.skippedOld,
		"reused":        r.reused,
		"skipped_count": r.skippedOld, "skipped_no_lrc": r.skippedNoLRC, "save_failed": r.saveFailed,
	}
	if cancelled {
		s["cancelled"] = true
	}
	r.j.SetSummary(s)
}

// PickLyricCandidate 定位用户选中的候选：前端带回正文时不再检索第二次
// （平台限流时原实现会 404 / 任务失败）；否则按 source+id / source+title 匹配。
func PickLyricCandidate(rec, cfg, choice core.Obj) (*core.Candidate, bool) {
	src := core.Str(choice["source"])
	cid := core.Str(choice["id"])
	if text := core.Str(choice["text"]); text != "" {
		return &core.Candidate{Source: src, ID: cid, Text: text}, true
	}
	cands := provider.SearchAll(rec, cfg, 5)
	for i := range cands {
		if cands[i].Source == src && cands[i].ID == cid {
			return &cands[i], true
		}
	}
	if title := core.Str(choice["title"]); title != "" {
		for i := range cands {
			if cands[i].Source == src && cands[i].Title == title {
				return &cands[i], true
			}
		}
	}
	return nil, false
}

// TrackIDsInAlbum 取该专辑下所有曲目 id，用于整张补歌词等任务。
func (m *Manager) TrackIDsInAlbum(albumID string) []string {
	var ids []string
	m.repo().Each(func(t core.Obj) {
		if core.Str(t["album_id"]) == albumID {
			ids = append(ids, core.Str(t["id"]))
		}
	})
	return ids
}

// 包级入口保留 Default 兼容；新代码/HTTP 走 (*Manager).Start*。
func TrackIDsInAlbum(albumID string) []string { return Default.TrackIDsInAlbum(albumID) }

func StartResolve(req core.Obj, title string) *Job    { return Default.StartResolve(req, title) }
func StartCandidates(req core.Obj, title string) *Job { return Default.StartCandidates(req, title) }
func StartArtistAliases() *Job                        { return Default.StartArtistAliases() }
func StartAlbumVersions(req core.Obj, title string) *Job {
	return Default.StartAlbumVersions(req, title)
}
func StartAlbumPreview(req core.Obj, title string) *Job { return Default.StartAlbumPreview(req, title) }
func StartVerify(req core.Obj, title string) *Job       { return Default.StartVerify(req, title) }
