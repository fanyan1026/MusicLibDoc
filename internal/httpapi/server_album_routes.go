package httpapi

// 专辑相关路由：候选检索/保存、版本查询、专辑改名、取消匹配。
// 大块逻辑（元数据编辑、批量标签）在 server_album_meta.go / server_album_tags.go。

import (
	"net/http"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// pickLyricCandidate 定位用户在候选弹窗里选中的歌词候选：前端带回正文时
// 不再检索第二次（平台限流时原实现会 404 / 任务失败）；否则按 source+id
// / source+title 重新匹配。只服务本文件的候选保存路由，所以留在传输层。
func pickLyricCandidate(rec map[string]any, cfg *provider.Runtime, choice map[string]any) (*core.Candidate, bool) {
	src := core.Str(choice["source"])
	cid := core.Str(choice["id"])
	if text := core.Str(choice["text"]); text != "" {
		return &core.Candidate{Source: src, ID: cid, Text: text}, true
	}
	cands := provider.SearchAll(model.TrackFromObj(rec), cfg, 5)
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

func (s *Server) candidates(r *http.Request) (httpkit.Response, error) {
	// 每次调用都会起一个串行打多平台的后台检索任务：与 /api/album/versions 同级，
	// 只读访客不能触发（否则可无限堆积队列、放大出网），管理员也限制并发排队数。
	if GatewayViewer(r) {
		return httpkit.Response{}, httpkit.NewHandlerError(403, "viewer_readonly", "只读访客不能检索歌词候选", nil)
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
		return httpkit.Response{}, httpkit.NewHandlerError(429, "too_many_jobs", "候选检索排队过多，请稍后再试", nil)
	}
	return httpkit.Response{Body: j.Snapshot()}, nil
}

func (s *Server) candidatesSave(r *http.Request) (httpkit.Response, error) {
	// postOnlyAPIs 已挡住网关只读访客；这里再显式拒绝一次，作为纵深防御。
	if GatewayViewer(r) {
		return httpkit.Response{}, httpkit.NewHandlerError(403, "viewer_readonly", "只读访客不能保存歌词候选", nil)
	}
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	if err := boolFieldsError(body, "dry_run", "zh_convert", "fill_meta"); err != nil {
		return httpkit.Response{}, err
	}
	id := core.Str(body["track_id"])
	track, err := s.trackByIDError(r, id, "曲目音频或歌词路径不在音乐目录内，已拒绝写入")
	if err != nil {
		return httpkit.Response{}, err
	}
	rec := track.Obj()
	base := core.CopyObj(rec)
	choice, _ := body["choice"].(map[string]any)
	dryRun, _ := body["dry_run"].(bool)
	snap := store.LoadConfigSnapshot()
	lyricOpt := core.LyricOptionsFromReq(body)
	lyricCfg := lyricRuntimeConfigSnapshot(snap)
	lyricCfg.Bi = lyricOpt.Bi
	hit, ok := pickLyricCandidate(rec, provider.NewRuntime(snap), choice)
	if !ok {
		return httpkit.Response{}, httpkit.NewHandlerError(404, "candidate_expired", "这份候选已经失效，请重新检索", nil)
	}
	// 单曲写入走统一任务入口（带同类队列上限）。文件层已有路径锁，写回走
	// CommitLyrics 三方合并；这里不再占扫描槽位，避免用户扫库期间无法换歌词。
	j := s.manager().StartLyricSave(id, model.TrackFromObj(rec), model.TrackFromObj(base), hit, dryRun, lyricCfg, lyricOpt)
	if j == nil {
		return httpkit.Response{}, httpkit.NewHandlerError(429, "too_many_jobs", "歌词写入排队过多，请稍后再试", nil)
	}
	return httpkit.Response{Body: j.Snapshot()}, nil
}

func (s *Server) albumVersions(r *http.Request) (httpkit.Response, error) {
	if GatewayViewer(r) {
		// 每次调用都会起后台任务，且任务要串行打多平台接口。只读访客不该有这个
		// 能力：既会占用队列把管理员发起的扫描排到后面，也是一条不必登录就能
		// 反复触发的出口。
		return httpkit.Response{}, httpkit.NewHandlerError(403, "viewer_readonly", "只读访客不能查询专辑版本", nil)
	}
	// 参数从 POST body 取：GET 起任务等于给 <img src> 开了个出口（顶层 postOnlyAPIs
	// 现在只放行 POST），查询串不再参与。
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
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
		return httpkit.Response{}, httpkit.NewHandlerError(429, "too_many_jobs", "专辑版本查询排队过多，请稍后再试", nil)
	}
	return httpkit.Response{Body: j.Snapshot()}, nil
}

func (s *Server) albumDownloadPreview(r *http.Request) (httpkit.Response, error) {
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	// 逐首检索平台歌词生成差异，曲目多时很慢，改为后台任务避免网关超时（504）。
	if err := boolFieldsError(body, "force_all"); err != nil {
		return httpkit.Response{}, err
	}
	forceAll, _ := body["force_all"].(bool)
	req := jobs.AlbumPreviewRequest{AlbumID: core.Str(body["album_id"]), ForceAll: forceAll}
	j := s.manager().StartAlbumPreview(req, "生成整张专辑预览")
	if j == nil {
		return httpkit.Response{}, httpkit.NewHandlerError(429, "too_many_jobs", "专辑预览排队过多，请稍后再试", nil)
	}
	return httpkit.Response{Body: j.Snapshot()}, nil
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

func (s *Server) albumName(r *http.Request) (httpkit.Response, error) {
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	albumID := core.Str(body["album_id"])
	if err := boolFieldsError(body, "download"); err != nil {
		return httpkit.Response{}, err
	}
	if albumID == "" {
		return httpkit.Response{}, httpkit.NewHandlerError(400, "missing_album_id", "缺少 album_id", nil)
	}
	meta := albummeta.BuildAlbumNameMeta(albumNameInputFromBody(body))
	if err := albummeta.SaveAlbumMeta(albumID, meta); err != nil {
		return httpkit.Response{}, httpkit.NewHandlerError(500, "album_meta_save_failed", "保存专辑信息失败："+err.Error(), model.NoteParams{"detail": err.Error()})
	}
	ids := s.manager().TrackIDsInAlbum(albumID)
	return httpkit.Response{Body: albumNameResponse{OK: true, Songs: len(ids), Job: albumNameDownloadJob(body, ids, s.manager())}}, nil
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

func (s *Server) albumUnmatch(r *http.Request) (httpkit.Response, error) {
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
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
		return httpkit.Response{}, httpkit.NewHandlerError(400, "missing_album_id", "缺少 album_id", nil)
	}
	if err := albummeta.DeleteAlbumMeta(ids...); err != nil {
		return httpkit.Response{}, httpkit.NewHandlerError(500, "unmatch_failed", "取消匹配失败："+err.Error(), model.NoteParams{"detail": err.Error()})
	}
	return httpkit.Response{Body: albumUnmatchResponse{OK: true, Count: len(ids)}}, nil
}

func (s *Server) albumsResolve(r *http.Request) (httpkit.Response, error) {
	body, err := readBody(r)
	if err != nil {
		return httpkit.Response{}, err
	}
	ids := core.ParseStringList(body["album_ids"])
	if err := boolFieldsError(body, "force"); err != nil {
		return httpkit.Response{}, err
	}
	if len(ids) == 0 {
		// 空 ids 以前会解析全库；误调用会把整库发到平台并写专辑元数据。
		return httpkit.Response{}, httpkit.NewHandlerError(400, "album_ids_empty", "album_ids 不能为空", nil)
	}
	// 匹配是长耗时网络任务，改为后台队列执行，HTTP 立即返回任务快照，
	// 避免飞牛网关/反代等待超时返回 504（前端表现为「响应解析失败」）。
	if cur := s.manager().ActiveByKind("resolve"); cur != nil {
		return httpkit.Response{Body: cur.Snapshot()}, nil
	}
	force, _ := body["force"].(bool)
	req := jobs.ResolveRequest{AlbumIDs: ids, Force: force}
	j := s.manager().StartResolve(req, "自动匹配专辑")
	if j == nil {
		return httpkit.Response{}, httpkit.NewHandlerError(429, "too_many_jobs", "专辑匹配排队过多，请稍后再试", nil)
	}
	return httpkit.Response{Body: j.Snapshot()}, nil
}

// registerAlbumRoutes routes: 专辑版本/改名/取消匹配。
func (s *Server) registerAlbumRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/album/versions", RequireAuth(httpkit.Handle(s.albumVersions)))
	mux.HandleFunc("/api/album/download/preview", RequireAuth(httpkit.Handle(s.albumDownloadPreview)))
	mux.HandleFunc("/api/album/name", RequireAuth(httpkit.Handle(s.albumName)))
	mux.HandleFunc("/api/album/unmatch", RequireAuth(httpkit.Handle(s.albumUnmatch)))
	mux.HandleFunc("/api/albums/resolve", RequireAuth(httpkit.Handle(s.albumsResolve)))
}
