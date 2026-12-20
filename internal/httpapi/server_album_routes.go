package httpapi

// 专辑相关路由：候选检索/保存、版本查询、专辑改名、取消匹配。
// 大块逻辑（元数据编辑、批量标签）在 server_album_meta.go / server_album_tags.go。

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func (s *Server) handleCandidates(w http.ResponseWriter, r *http.Request) {
	// 每次调用都会起一个串行打多平台的后台检索任务：与 /api/album/versions 同级，
	// 只读访客不能触发（否则可无限堆积队列、放大出网），管理员也限制并发排队数。
	if GatewayViewer(r) {
		WriteErrC(w, 403, "viewer_readonly", "只读访客不能检索歌词候选", nil)
		return
	}
	q := r.URL.Query()
	// 多源检索 + 逐条拉正文耗时长，改为后台任务：接口秒回 job 快照，
	// 结果通过 /api/job 的 summary 返回，避免飞牛网关超时（504）。
	req := core.Obj{"track_id": q.Get("track_id")}
	// sources 是前端在候选弹窗里勾选的平台代号（如 netease,qq）；空 = 全部启用的平台。
	for _, k := range []string{"title", "artist", "album", "sources"} {
		if v := q.Get(k); v != "" {
			req[k] = v
		}
	}
	// 闸门在 Start* 内部与入队同锁判定（r23 P3-09）：返回 nil 就是排队已满，
	// 不能再像以前那样先 ActiveCount 再 Submit，那两步之间能挤进任意多个请求。
	j := jobs.StartCandidates(req, "检索歌词候选")
	if j == nil {
		WriteErrC(w, 429, "too_many_jobs", "候选检索排队过多，请稍后再试", nil)
		return
	}
	WriteJSON(w, 200, j.Snapshot())
}

func (s *Server) handleCandidatesSave(w http.ResponseWriter, r *http.Request) {
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	id := core.Str(body["track_id"])
	rec := jobs.TrackByID(id)
	if rec == nil {
		WriteErrC(w, 404, "track_not_found", "曲目不存在", nil)
		return
	}
	base := core.CopyObj(rec)
	if !jobs.TrackLrcPathOK(rec) {
		WriteErrC(w, 403, "track_path_outside_library", "曲目音频或歌词路径不在音乐目录内，已拒绝写入", nil)
		return
	}
	choice, _ := body["choice"].(core.Obj)
	dryRun, _ := body["dry_run"].(bool)
	cfg := store.LoadConfig()
	lyricOpt := core.LyricOptionsFromReq(body)
	cfg["bi"] = lyricOpt.Bi
	hit, ok := pickLyricCandidate(rec, cfg, choice)
	if !ok {
		WriteErrC(w, 404, "candidate_expired", "这份候选已经失效，请重新检索", nil)
		return
	}
	j := jobs.NewJob("写入歌词", "save")
	// 单曲写入只有一步：显式给 total，避免前端进度条长期为 0%。
	j.SetTotal(1)
	jobs.Default.Submit(j, func(j *jobs.Job) {
		applyLyricSave(j, id, rec, base, hit, dryRun, cfg, lyricOpt)
	})
	WriteJSON(w, 200, j.Snapshot())
}

// pickLyricCandidate 定位用户选中的候选：前端带回正文时不再检索第二次
// （平台限流时原实现会 404 / 任务失败）；否则按 source+id / source+title 匹配。
func pickLyricCandidate(rec core.Obj, cfg core.Obj, choice core.Obj) (*core.Candidate, bool) {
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

// applyLyricSave 是一次「写入歌词」任务的完整步骤体。
func applyLyricSave(j *jobs.Job, id string, rec, base core.Obj, hit *core.Candidate, dryRun bool, cfg core.Obj, lyricOpt core.LyricWriteOptions) {
	path, lines, err := fix.SaveLyricWithOptions(rec, hit.Text, dryRun, lyricOpt)
	if err != nil {
		// 与 1.8.38 Python 版一致：候选只有说明文字、没有时间轴时，不报任务失败，
		// 按纯音乐处理（标记 + 写占位歌词），避免用户点「使用这份歌词」只看到失败。
		if !core.ParseText(hit.Text).HasTimeline && strings.Contains(err.Error(), "没有时间轴") {
			applyNoTimelineLyric(j, id, rec, base, dryRun, cfg)
			return
		}
		j.Logf("ERROR", err.Error())
		j.SetStatus("error")
		return
	}
	j.LogP("info", fmt.Sprintf("%s：%s 写入 %d 行", core.Str(rec["name"]), hit.Source, lines), "lrc_written", core.Obj{"name": core.Str(rec["name"]), "source": hit.Source, "lines": lines})
	if !dryRun {
		// 歌词已经换成别的候选，来源标记必须跟着换：它记录的正是「当前这份正文
		// 有没有合入平台官方译文」。沿用上一份歌词的结论，会把换进来的原词当成
		// 「有官方译文」的强证据，一键整理就会按译文格式改写原词。
		rec["lrc_trans"] = hit.Trans
		rec["lrc_path"] = path
		rec["lrc_name"] = filepath.Base(path)
		fresh := jobs.RecheckTrack(rec, path, cfg)
		if err := jobs.SaveTrackBatch([]core.Obj{fresh}, []core.Obj{base}); err != nil {
			j.LogP("error", "歌词文件已写入，但曲库保存失败："+err.Error(), "lrc_db_save_failed", core.Obj{"detail": err.Error()})
			j.SetSummary(core.Obj{"error": "歌词文件已写入，但曲库保存失败"})
			j.SetStatus("error")
			return
		}
	}
	j.SetSummary(core.Obj{"applied": []interface{}{core.Obj{"id": id, "name": core.Str(rec["name"]),
		"details": fmt.Sprintf("%s → %d 行", hit.Source, lines)}}})
	j.Tick(1, "")
	j.SetStage("完成", fmt.Sprintf("已写入 %d 行", lines))
	j.SetStatus("done")
}

// applyNoTimelineLyric 处理「候选只有说明文字」：按纯音乐标记 + 写占位歌词。
// 阶段/日志/结果都带稳定 code，中文 msg 只作旧客户端兜底。
func applyNoTimelineLyric(j *jobs.Job, id string, rec, base core.Obj, dryRun bool, cfg core.Obj) {
	ok, code, msg, params := fix.SetFlag(rec, "instrumental", true, dryRun)
	if !dryRun {
		// 换成占位歌词后，原来的「有官方译文」不再成立：来源标记跟着清掉，
		// 否则下次扫描会拿它当依据，把占位歌词误报成双语未整理。
		delete(rec, "lrc_trans")
		fresh := jobs.RecheckTrack(rec, core.Str(rec["lrc_path"]), cfg)
		if err := jobs.SaveTrackBatch([]core.Obj{fresh}, []core.Obj{base}); err != nil {
			j.LogP("error", "占位歌词已写入，但曲库保存失败："+err.Error(), "lrc_placeholder_db_save_failed", core.Obj{"detail": err.Error()})
			j.SetSummary(core.Obj{"error": "占位歌词已写入，但曲库保存失败"})
			j.SetStatus("error")
			return
		}
	}
	logCode := "lrc_no_timeline_instrumental"
	if !ok || code == "flag_instrumental_placeholder_failed" {
		logCode = "inst_write_failed"
	}
	j.LogP("warn", fmt.Sprintf("%s：%s", core.Str(rec["name"]), msg), logCode,
		core.Obj{"name": core.Str(rec["name"])})
	j.SetSummary(core.Obj{"applied": []interface{}{core.Obj{
		"id": id, "name": core.Str(rec["name"]),
		// details 是中文兜底（旧前端）；带 reason_code 时新前端按码本地化。
		"details":     "候选没有时间轴，已按纯音乐处理",
		"reason_code": code, "reason_params": params}}})
	j.Tick(1, "")
	j.SetStageC("完成", "候选没有时间轴，已按纯音乐处理", "lrc_no_timeline_instrumental", core.Obj{})
	j.SetStatus("done")
}

func (s *Server) handleAlbumVersions(w http.ResponseWriter, r *http.Request) {
	if GatewayViewer(r) {
		// 每次调用都会起后台任务，且任务要串行打多平台接口。只读访客不该有这个
		// 能力：既会占用队列把管理员发起的扫描排到后面，也是一条不必登录就能
		// 反复触发的出口。
		WriteErrC(w, 403, "viewer_readonly", "只读访客不能查询专辑版本", nil)
		return
	}
	// 参数从 POST body 取：GET 起任务等于给 <img src> 开了个出口（顶层 postOnlyAPIs
	// 现在只放行 POST），查询串不再参与。
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	req := core.Obj{"album_id": core.Str(body["album_id"]), "album_name": core.Str(body["album_name"]),
		"artist": core.Str(body["artist"]), "platforms": core.Str(body["platforms"])}
	j := jobs.StartAlbumVersions(req, "查询专辑版本")
	if j == nil {
		// 同一类任务最多同时在跑/排队 8 个，判定在 Start* 内部与入队同锁。
		WriteErrC(w, 429, "too_many_jobs", "专辑版本查询排队过多，请稍后再试", nil)
		return
	}
	WriteJSON(w, 200, j.Snapshot())
}

func (s *Server) handleAlbumDownloadPreview(w http.ResponseWriter, r *http.Request) {
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	// 逐首检索平台歌词生成差异，曲目多时很慢，改为后台任务避免网关超时（504）。
	j := jobs.StartAlbumPreview(body, "生成整张专辑预览")
	if j == nil {
		WriteErrC(w, 429, "too_many_jobs", "专辑预览排队过多，请稍后再试", nil)
		return
	}
	WriteJSON(w, 200, j.Snapshot())
}

func (s *Server) handleAlbumName(w http.ResponseWriter, r *http.Request) {
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	albumID := core.Str(body["album_id"])
	if albumID == "" {
		WriteErrC(w, 400, "missing_album_id", "缺少 album_id", nil)
		return
	}
	if err := albummeta.SaveAlbumMeta(albumID, buildAlbumNameMeta(body)); err != nil {
		WriteErrC(w, 500, "album_meta_save_failed", "保存专辑信息失败："+err.Error(), core.Obj{"detail": err.Error()})
		return
	}
	ids := albumTrackIDs(albumID)
	WriteJSON(w, 200, core.Obj{"ok": true, "songs": len(ids), "job": albumNameDownloadJob(body, ids)})
}

// buildAlbumNameMeta 组装专辑匹配结果：曲目列表缺失时按 album_meta_id 回查详情。
func buildAlbumNameMeta(body core.Obj) core.Obj {
	source := core.OrDefault(core.Str(body["source"]), "手动")
	pid := core.Str(body["album_meta_id"])
	if pid == "" {
		pid = core.Str(body["id"])
	}
	var songs []interface{}
	if v, ok := body["songs"].([]interface{}); ok {
		songs = v
	}
	var songsMeta []interface{}
	if v, ok := body["songs_meta"].([]interface{}); ok {
		songsMeta = v
	}
	tracksTotal := core.NumOr(body["tracks_total"], 0)
	if pid != "" && len(songs) == 0 {
		if det := albummeta.AlbumDetailFor(store.LoadConfig(), source, pid); det != nil {
			songs = core.ToAnySlice(det.Songs)
			songsMeta = albummeta.SongsMetaAny(det.SongsMeta)
			if tracksTotal == 0 {
				tracksTotal = float64(albummeta.OrDefaultInt(det.Size, len(det.Songs)))
			}
		}
	}
	return core.Obj{"name": core.Str(body["name"]), "artist": core.Str(body["artist"]),
		"year": core.NumOr(body["year"], 0), "source": source, "id": pid,
		"tracks_total": tracksTotal, "songs": songs, "songs_meta": songsMeta,
		"score": core.NumOr(body["score"], 100), "title_rate": core.NumOr(body["title_rate"], 0),
		"version_diff": 0, "checked": time.Now().Unix(),
		"manual": true, "state": "auto"}
}

// albumTrackIDs 取该专辑下所有曲目 id，用于整张补歌词。
func albumTrackIDs(albumID string) []string {
	var ids []string
	jobs.TrackEach(func(t core.Obj) {
		if core.Str(t["album_id"]) == albumID {
			ids = append(ids, core.Str(t["id"]))
		}
	})
	return ids
}

// albumNameDownloadJob 只在前端明确要求下载时排队；默认只记录匹配。
// 下载必须走差异预览确认，避免「选个版本就整张覆盖」。
func albumNameDownloadJob(body core.Obj, ids []string) interface{} {
	download, _ := body["download"].(bool)
	if !download || len(ids) == 0 {
		return nil
	}
	j := jobs.StartDownload(core.Obj{"ids": ids, "dry_run": false}, "整张专辑补歌词")
	if j == nil {
		// 已有下载任务在跑：专辑匹配仍然成功，只是本次补歌词没排上队。
		return core.Obj{"error": "已有下载任务在进行，跳过本次补歌词"}
	}
	return j.Snapshot()
}

func (s *Server) handleAlbumUnmatch(w http.ResponseWriter, r *http.Request) {
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	var ids []string
	if v, ok := body["ids"].([]interface{}); ok {
		for _, x := range v {
			if s := strings.TrimSpace(core.Str(x)); s != "" {
				ids = append(ids, s)
			}
		}
	}
	if id := strings.TrimSpace(core.Str(body["album_id"])); id != "" {
		found := false
		for _, x := range ids {
			if x == id {
				found = true
			}
		}
		if !found {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		WriteErrC(w, 400, "missing_album_id", "缺少 album_id", nil)
		return
	}
	if err := albummeta.DeleteAlbumMeta(ids...); err != nil {
		WriteErrC(w, 500, "unmatch_failed", "取消匹配失败："+err.Error(), core.Obj{"detail": err.Error()})
		return
	}
	WriteJSON(w, 200, core.Obj{"ok": true, "count": len(ids)})
}

func (s *Server) handleAlbumsResolve(w http.ResponseWriter, r *http.Request) {
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	ids := core.ParseStringList(body["album_ids"])
	if len(ids) == 0 {
		// 空 ids 以前会解析全库；误调用会把整库发到平台并写专辑元数据。
		WriteErrC(w, 400, "album_ids_empty", "album_ids 不能为空", nil)
		return
	}
	// 匹配是长耗时网络任务，改为后台队列执行，HTTP 立即返回任务快照，
	// 避免飞牛网关/反代等待超时返回 504（前端表现为「响应解析失败」）。
	if cur := jobs.Default.ActiveByKind("resolve"); cur != nil {
		WriteJSON(w, 200, cur.Snapshot())
		return
	}
	j := jobs.StartResolve(body, "自动匹配专辑")
	WriteJSON(w, 200, j.Snapshot())
}

// registerAlbumRoutes routes: 专辑版本/改名/取消匹配。
func (s *Server) registerAlbumRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/album/versions", RequireAuth(s.handleAlbumVersions))
	mux.HandleFunc("/api/album/download/preview", RequireAuth(s.handleAlbumDownloadPreview))
	mux.HandleFunc("/api/album/name", RequireAuth(s.handleAlbumName))
	mux.HandleFunc("/api/album/unmatch", RequireAuth(s.handleAlbumUnmatch))
	mux.HandleFunc("/api/albums/resolve", RequireAuth(s.handleAlbumsResolve))
}
