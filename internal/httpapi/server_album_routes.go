package httpapi

// 专辑相关路由：候选检索/保存、版本查询、专辑改名、取消匹配。
// 大块逻辑（元数据编辑、批量标签）在 server_album_meta.go / server_album_tags.go。

import (
	"net/http"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// pickLyricCandidate 定位用户在候选弹窗里选中的歌词候选：前端带回正文时
// 不再检索第二次（平台限流时原实现会 404 / 任务失败）；否则按 source+id
// / source+title 重新匹配。只服务本文件的候选保存路由，所以留在传输层。
func pickLyricCandidate(rec, cfg, choice map[string]any) (*core.Candidate, bool) {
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
	req := jobs.CandidatesRequest{
		TrackID: q.Get("track_id"),
		Title:   q.Get("title"),
		Artist:  q.Get("artist"),
		Album:   q.Get("album"),
		Sources: q.Get("sources"), // 前端候选弹窗勾选的平台代号，空 = 全部启用来源
	}
	// 闸门在 Start* 内部与入队同锁判定：返回 nil 就是排队已满，
	// 不能再像以前那样先 ActiveCount 再 Submit，那两步之间能挤进任意多个请求。
	j := s.manager().StartCandidates(req, "检索歌词候选")
	if j == nil {
		WriteErrC(w, 429, "too_many_jobs", "候选检索排队过多，请稍后再试", nil)
		return
	}
	WriteJSON(w, 200, j.Snapshot())
}

func (s *Server) handleCandidatesSave(w http.ResponseWriter, r *http.Request) {
	// postOnlyAPIs 已挡住网关只读访客；这里再显式拒绝一次，作为纵深防御。
	if GatewayViewer(r) {
		WriteErrC(w, 403, "viewer_readonly", "只读访客不能保存歌词候选", nil)
		return
	}
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	if !requireBoolFields(w, body, "dry_run", "zh_convert", "fill_meta") {
		return
	}
	id := core.Str(body["track_id"])
	track, found := s.repo().GetTrack(id)
	if !found {
		WriteErrC(w, 404, "track_not_found", "曲目不存在", nil)
		return
	}
	rec := track.Obj()
	base := core.CopyObj(rec)
	if !s.repo().LrcPathOK(track) {
		WriteErrC(w, 403, "track_path_outside_library", "曲目音频或歌词路径不在音乐目录内，已拒绝写入", nil)
		return
	}
	if !TrackACLAllows(r, track) {
		WriteErrC(w, 403, "track_access_denied", "当前用户无权访问该曲目", nil)
		return
	}
	choice, _ := body["choice"].(map[string]any)
	dryRun, _ := body["dry_run"].(bool)
	cfg := store.LoadConfig()
	lyricOpt := core.LyricOptionsFromReq(body)
	cfg["bi"] = lyricOpt.Bi
	hit, ok := pickLyricCandidate(rec, cfg, choice)
	if !ok {
		WriteErrC(w, 404, "candidate_expired", "这份候选已经失效，请重新检索", nil)
		return
	}
	// 单曲写入走统一任务入口（带同类队列上限）。文件层已有路径锁，写回走
	// CommitLyrics 三方合并；这里不再占扫描槽位，避免用户扫库期间无法换歌词。
	j := s.manager().StartLyricSave(id, model.TrackFromObj(rec), model.TrackFromObj(base), hit, dryRun, lyricRuntimeConfig(cfg), lyricOpt)
	if j == nil {
		WriteErrC(w, 429, "too_many_jobs", "歌词写入排队过多，请稍后再试", nil)
		return
	}
	WriteJSON(w, 200, j.Snapshot())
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
	req := jobs.AlbumVersionsRequest{
		AlbumID:   core.Str(body["album_id"]),
		AlbumName: core.Str(body["album_name"]),
		Artist:    core.Str(body["artist"]),
		Platforms: core.Str(body["platforms"]),
	}
	j := s.manager().StartAlbumVersions(req, "查询专辑版本")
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
	if !requireBoolFields(w, body, "force_all") {
		return
	}
	forceAll, _ := body["force_all"].(bool)
	req := jobs.AlbumPreviewRequest{AlbumID: core.Str(body["album_id"]), ForceAll: forceAll}
	j := s.manager().StartAlbumPreview(req, "生成整张专辑预览")
	if j == nil {
		WriteErrC(w, 429, "too_many_jobs", "专辑预览排队过多，请稍后再试", nil)
		return
	}
	WriteJSON(w, 200, j.Snapshot())
}

// albumNameInputFromBody 把 /api/album/name 的请求体解析成专辑匹配命令。
// album_meta_id 优先于旧字段 id；显式 score（包括 0）原样透传，缺失时由
// albummeta.BuildAlbumNameMeta 使用 100 默认值。
func albumNameInputFromBody(body RequestBody) albummeta.AlbumNameInput {
	in := albummeta.AlbumNameInput{
		Name:        core.Str(body["name"]),
		Artist:      core.Str(body["artist"]),
		Source:      core.Str(body["source"]),
		PlatformID:  core.Str(body["album_meta_id"]),
		Year:        core.NumOr(body["year"], 0),
		TracksTotal: core.NumOr(body["tracks_total"], 0),
		TitleRate:   core.NumOr(body["title_rate"], 0),
	}
	if in.PlatformID == "" {
		in.PlatformID = core.Str(body["id"])
	}
	if v, ok := body["score"]; ok {
		score := core.NumOr(v, 100)
		in.Score = &score
	}
	if songs, ok := body["songs"].([]interface{}); ok {
		in.Songs = songs
	}
	if songsMeta, ok := body["songs_meta"].([]interface{}); ok {
		in.SongsMeta = songsMeta
	}
	return in
}

func (s *Server) handleAlbumName(w http.ResponseWriter, r *http.Request) {
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	albumID := core.Str(body["album_id"])
	if !requireBoolFields(w, body, "download") {
		return
	}
	if albumID == "" {
		WriteErrC(w, 400, "missing_album_id", "缺少 album_id", nil)
		return
	}
	meta := albummeta.BuildAlbumNameMeta(albumNameInputFromBody(body))
	if err := albummeta.SaveAlbumMeta(albumID, meta); err != nil {
		WriteErrC(w, 500, "album_meta_save_failed", "保存专辑信息失败："+err.Error(), model.NoteParams{"detail": err.Error()})
		return
	}
	ids := s.manager().TrackIDsInAlbum(albumID)
	WriteJSON(w, 200, albumNameResponse{OK: true, Songs: len(ids), Job: albumNameDownloadJob(body, ids, s.manager())})
}

// albumNameResponse 保存专辑信息并可选排队补歌词；job 为任务快照或跳过说明。
type albumNameResponse struct {
	OK    bool `json:"ok"`
	Songs int  `json:"songs"`
	Job   any  `json:"job"`
}

type albumNameDownloadSkipped struct {
	Error string `json:"error"`
}

type albumUnmatchResponse struct {
	OK    bool `json:"ok"`
	Count int  `json:"count"`
}

// albumNameDownloadJob 只在前端明确要求下载时排队；默认只记录匹配。
// 下载必须走差异预览确认，避免「选个版本就整张覆盖」。
func albumNameDownloadJob(body RequestBody, ids []string, m *jobs.Manager) interface{} {
	download, _ := body["download"].(bool)
	if !download || len(ids) == 0 {
		return nil
	}
	j := m.StartDownload(jobs.DownloadRequest{IDs: ids, HasIDs: true}, "整张专辑补歌词")
	if j == nil {
		// 已有下载任务在跑：专辑匹配仍然成功，只是本次补歌词没排上队。
		return albumNameDownloadSkipped{Error: "已有下载任务在进行，跳过本次补歌词"}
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
		WriteErrC(w, 500, "unmatch_failed", "取消匹配失败："+err.Error(), model.NoteParams{"detail": err.Error()})
		return
	}
	WriteJSON(w, 200, albumUnmatchResponse{OK: true, Count: len(ids)})
}

func (s *Server) handleAlbumsResolve(w http.ResponseWriter, r *http.Request) {
	body, ok := ReadBodyOrReject(w, r)
	if !ok {
		return
	}
	ids := core.ParseStringList(body["album_ids"])
	if !requireBoolFields(w, body, "force") {
		return
	}
	if len(ids) == 0 {
		// 空 ids 以前会解析全库；误调用会把整库发到平台并写专辑元数据。
		WriteErrC(w, 400, "album_ids_empty", "album_ids 不能为空", nil)
		return
	}
	// 匹配是长耗时网络任务，改为后台队列执行，HTTP 立即返回任务快照，
	// 避免飞牛网关/反代等待超时返回 504（前端表现为「响应解析失败」）。
	if cur := s.manager().ActiveByKind("resolve"); cur != nil {
		WriteJSON(w, 200, cur.Snapshot())
		return
	}
	force, _ := body["force"].(bool)
	req := jobs.ResolveRequest{AlbumIDs: ids, Force: force}
	j := s.manager().StartResolve(req, "自动匹配专辑")
	if j == nil {
		WriteErrC(w, 429, "too_many_jobs", "专辑匹配排队过多，请稍后再试", nil)
		return
	}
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
