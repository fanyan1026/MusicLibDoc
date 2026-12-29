package httpapi

import (
	"net/http"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// tagTrackEdit 是逐首覆盖的标题/曲序（刮削预览「按预览写入」用：每首建议不同）。
type tagTrackEdit struct {
	title string
	track string
}

// tagEditReq 是「按目录批量改标签」一次请求的全部入参（已校验）。
type tagEditReq struct {
	dir         string
	albumName   string
	albumArtist string
	artist      string
	title       string
	track       string
	perTrack    map[string]tagTrackEdit
	cover       []byte
	coverIntent bool
	dryRun      bool
	idSet       map[string]bool
}

// tagEditFail 描述单首曲目的失败原因：错误码 + 中文兜底 + 本地化参数。
type tagEditFail struct {
	code   string
	msg    string
	params app.TagEditFailParams
}

type tagEditResponse struct {
	OK         bool                     `json:"ok"`
	Dir        string                   `json:"dir"`
	Count      int                      `json:"count"`
	Changed    int                      `json:"changed"`
	Failed     []string                 `json:"failed"`
	ErrorItems []app.TagEditFailureItem `json:"error_items"`
	DryRun     bool                     `json:"dry_run"`
	// Partial 表示音频标签已写盘，但租约失效导致曲库索引未保存。
	Partial bool   `json:"partial,omitempty"`
	Aborted string `json:"aborted,omitempty"`
	Skipped int    `json:"skipped,omitempty"`
}

// tagEditPartialResponse 在标签已写盘但租约失效、索引未保存时返回显式部分完成。
func tagEditPartialResponse(dir string, res app.TagEditResult) httpkit.Response {
	return httpkit.Response{Body: tagEditResponse{
		OK: false, Partial: true, Aborted: "manual_write_lease_expired",
		Dir: dir, Count: res.Total, Changed: res.Changed, Failed: res.Failed,
		ErrorItems: res.FailedItems, Skipped: res.Skipped,
	}}
}

type albumTagPreviewAlbum struct {
	Name   string  `json:"name"`
	Artist string  `json:"artist"`
	Year   float64 `json:"year"`
	Source string  `json:"source"`
	ID     string  `json:"id"`
}

type albumTagPreviewTrack struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Title        string   `json:"title"`
	Artist       string   `json:"artist"`
	TrackNo      string   `json:"track_no"`
	SuggestNo    *float64 `json:"suggest_no,omitempty"`
	SuggestTitle *string  `json:"suggest_title,omitempty"`
	Match        *string  `json:"match,omitempty"`
}

type albumTagPreviewResponse struct {
	OK      bool                   `json:"ok"`
	AlbumID string                 `json:"album_id"`
	Matched bool                   `json:"matched"`
	Kind    string                 `json:"kind"`
	Album   albumTagPreviewAlbum   `json:"album"`
	Tracks  []albumTagPreviewTrack `json:"tracks"`
}

func (s *Server) tracksTagsEdit(r *http.Request) (httpkit.Response, error) {
	// 可能携带封面 data URL（12MB 原图 base64 后约 16MB），放宽请求体限额。
	body, err := readBodyLimit(r, MaxCoverBodyBytes)
	if err != nil {
		return httpkit.Response{}, err
	}
	if err := boolFieldsError(body, "dry_run", "has_cover"); err != nil {
		return httpkit.Response{}, err
	}
	req, err := decodeTagEdit(body)
	if err != nil {
		return httpkit.Response{}, err
	}
	var token uint64
	if !req.dryRun {
		token, err = s.beginManualWriteError(r)
		if err != nil {
			return httpkit.Response{}, err
		}
		defer jobs.ReleaseScanSlot("manual-write", token)
	}
	targets, err := selectTagEditTargetsOrErr(req, s.repo())
	if err != nil {
		return httpkit.Response{}, err
	}
	if !req.dryRun {
		if err := manualWriteLeaseError(token); err != nil {
			return httpkit.Response{}, err
		}
	}
	res := app.ApplyTagEdits(targets, toAppTagEdit(req), manualWriteAlive(req.dryRun, token))
	defer res.ReleasePins()
	// 专辑名 / 专辑艺人任一变化后按扫描口径整组重算 album_id（组内投票
	// 专辑艺人、整组共享一个 id），保持曲库分组与下一次扫描一致；逐首拿
	// artist_main 计算会让合辑 / feat 专辑按演唱者裂成 N 张单曲卡。
	// 只改封面时不算：曲库可能因别名配置变化等原因与当前投票口径存在
	// 差异，这时重算只改到勾选曲目、同组其余曲目留在旧 id，反而裂卡。
	recs := res.Recs
	var reid map[string]map[string]bool
	if !req.dryRun && (res.Canceled || !jobs.ScanSlotLeaseValid("manual-write", token)) {
		return tagEditPartialResponse(req.dir, res), nil
	}
	if res.TagsChanged {
		recsObj := model.TracksToObj(recs)
		reid = recomputeAlbumIDsForRecs(collectTracksForRecompute(s.repo(), recsObj), recsObj)
		recs = model.TracksFromObj(recsObj)
	}
	if !req.dryRun && len(recs) > 0 {
		if err := s.repo().SaveTracks(recs, res.Bases); err != nil {
			return httpkit.Response{}, httpkit.NewHandlerError(500, "tags_saved_index_failed", "标签已写入，但曲库索引保存失败："+err.Error(), model.NoteParams{"detail": err.Error()})
		}
		// 匹配元数据跟着 album_id 迁移：新卡保留旧卡的平台映射/锁定状态，
		// 旧 id 已无曲目归属则一并清理，避免幽灵专辑。
		migrateAlbumMetaAfterReidWithRepo(s.repo(), reid, req.albumName, res.ArtistChanged, recs)
	}
	return httpkit.Response{Body: tagEditResponse{OK: len(res.Failed) == 0, Dir: req.dir, Count: res.Total,
		Changed: res.Changed, Failed: res.Failed, ErrorItems: res.FailedItems, DryRun: req.dryRun}}, nil
}

// decodeTagEdit 解析并校验入参：封面归一化、勾选集合、空值/超长检查。
func decodeTagEdit(body RequestBody) (tagEditReq, error) {
	// dry_run 的类型已在 handler 入口由 boolFieldsError 严格校验，这里只取布尔值。
	dryRun, _ := body["dry_run"].(bool)
	req := tagEditReq{
		dir:         strings.TrimSpace(core.Str(body["dir"])),
		albumName:   strings.TrimSpace(core.Str(body["album_name"])),
		albumArtist: strings.TrimSpace(core.Str(body["album_artist"])),
		artist:      strings.TrimSpace(core.Str(body["artist"])), // 曲目演唱者，与专辑艺人分开
		title:       strings.TrimSpace(core.Str(body["title"])),
		track:       strings.TrimSpace(core.Str(body["track"])),
		dryRun:      dryRun,
	}
	if req.dir == "" {
		return req, httpkit.NewHandlerError(400, "missing_dir_path", "缺少目录路径", nil)
	}
	// items 是逐首的标题/曲序覆盖：[{id, title, track}]。刮削预览每首建议不同，
	// 不能用一个公共 title/track 套整张。
	perTrack, err := decodeTagPerTrack(body)
	if err != nil {
		return req, err
	}
	req.perTrack = perTrack
	cover, err := decodeCoverData(body)
	if err != nil {
		return req, err
	}
	req.cover = cover
	if raw, has := body["ids"]; has {
		ids := core.ParseStringList(raw)
		if len(ids) == 0 {
			return req, httpkit.NewHandlerError(400, "no_tracks_selected", "未选择曲目", nil)
		}
		req.idSet = make(map[string]bool, len(ids))
		for _, id := range ids {
			req.idSet[id] = true
		}
	}
	if err := validateTagEditFields(body, &req); err != nil {
		return req, err
	}
	return req, nil
}

// validateTagEditFields 校验封面意图与各文本字段长度，语义与旧 WriteErrC 一致。
func validateTagEditFields(body RequestBody, req *tagEditReq) error {
	// 预检只需要「会改封面」这个事实：前端不带 12MB 图的 base64（省请求体和解码），
	// 用 has_cover 表达意图；实写时仍然必须有真实字节，绝不允许只凭意图写空封面。
	req.coverIntent = tagEditCoverIntent(body, req.cover, req.dryRun)
	if req.albumName == "" && req.albumArtist == "" && req.artist == "" && req.title == "" && req.track == "" &&
		len(req.perTrack) == 0 && !req.coverIntent {
		return httpkit.NewHandlerError(400, "album_meta_empty", "专辑名、专辑艺人、演唱者、标题、曲序、封面至少提供一个", nil)
	}
	if len(req.albumName) > 200 || len(req.albumArtist) > 200 || len(req.artist) > 200 {
		return httpkit.NewHandlerError(400, "album_meta_too_long", "专辑名/专辑艺人/演唱者过长", nil)
	}
	if len(req.title) > 300 || len(req.track) > 32 {
		return httpkit.NewHandlerError(400, "album_meta_too_long", "标题/曲序过长", nil)
	}
	return nil
}

// decodeTagPerTrack 解析 items 逐首覆盖（id → 标题/曲序）；超长时返回 400 错误。
func decodeTagPerTrack(body RequestBody) (map[string]tagTrackEdit, error) {
	raw, has := body["items"]
	if !has {
		return nil, nil
	}
	arr, ok := raw.([]interface{})
	if !ok {
		return nil, nil
	}
	perTrack := make(map[string]tagTrackEdit, len(arr))
	for _, it := range arr {
		o, ok := it.(map[string]interface{})
		if !ok {
			continue
		}
		id := strings.TrimSpace(core.Str(o["id"]))
		if id == "" {
			continue
		}
		ov := tagTrackEdit{
			title: strings.TrimSpace(core.Str(o["title"])),
			track: strings.TrimSpace(core.Str(o["track"])),
		}
		if len(ov.title) > 300 || len(ov.track) > 32 {
			return nil, httpkit.NewHandlerError(400, "album_meta_too_long", "标题/曲序过长", nil)
		}
		if ov.title != "" || ov.track != "" {
			perTrack[id] = ov
		}
	}
	return perTrack, nil
}

// decodeCoverData 解码请求体里的可选统一封面；空串表示不改封面。
func decodeCoverData(body RequestBody) ([]byte, error) {
	b, fail := decodeCoverRaw(core.Str(body["cover_data"]))
	if fail != nil {
		return nil, httpkit.NewHandlerError(400, fail.code, fail.msg, fail.params)
	}
	return b, nil
}

func (s *Server) albumTagPreview(r *http.Request) (httpkit.Response, error) {
	albumID := r.URL.Query().Get("album_id")
	if albumID == "" {
		return httpkit.Response{}, httpkit.NewHandlerError(400, "missing_album_id", "缺少 album_id", nil)
	}
	var tracks []model.Track
	s.repo().Each(func(t model.Track) {
		if t.AlbumID == albumID {
			tracks = append(tracks, t)
		}
	})
	if len(tracks) == 0 {
		return httpkit.Response{}, httpkit.NewHandlerError(404, "album_not_found_or_empty", "专辑不存在或没有曲目", nil)
	}
	metas := albummeta.LoadAlbumMeta()
	meta := map[string]any{}
	if m, ok := metas[albumID].(map[string]any); ok && m != nil {
		meta = core.CopyObj(m)
	}
	name := core.Str(meta["name"])
	if name == "" {
		name = core.Str(tracks[0].Extra["album_name"])
	}
	artist := core.Str(meta["artist"])
	if artist == "" {
		artist = tracks[0].AlbumArtist
	}
	slots, kind := albummeta.TrackSlotMap(model.TracksToObj(tracks), meta)
	views := make([]albumTagPreviewTrack, 0, len(tracks))
	for _, t := range tracks {
		item := albumTagPreviewTrack{
			ID:      t.ID,
			Name:    t.Name,
			Title:   t.Title,
			Artist:  t.Artist,
			TrackNo: t.TrackNo,
		}
		if s, ok := slots[t.ID]; ok {
			no := core.NumOr(s["no"], 0)
			title := core.Str(s["title"])
			match := core.Str(s["how"])
			item.SuggestNo = &no
			item.SuggestTitle = &title
			item.Match = &match
		}
		views = append(views, item)
	}
	return httpkit.Response{Body: albumTagPreviewResponse{
		OK: true, AlbumID: albumID, Matched: kind != "no_songs", Kind: kind,
		Album: albumTagPreviewAlbum{Name: name, Artist: artist,
			Year: core.NumOr(meta["year"], 0), Source: core.Str(meta["source"]),
			ID: core.Str(meta["id"])},
		Tracks: views,
	}}, nil
}

// registerAlbumEditRoutes routes: 专辑与曲目的标签/封面写入（含预检）。
func (s *Server) registerAlbumEditRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/album/meta/edit", RequireAuth(httpkit.Handle(s.albumMetaEdit)))
	// 目录视图专属：按勾选曲目批量写 album / album_artist 标签，可选统一替换内嵌封面。
	// 与 album/meta/edit 的区别是按 album_dir 取曲目，不走 album_id 归并，
	// 因此同名多版本/被并到一张卡的专辑也能按各自文件夹分别写。
	// ids 是右侧勾选集合：给了就只写这些曲目，且每首仍必须落在 dir（含子目录）内，
	// 防止伪造 id 越过目录边界写别的文件夹；不给 ids 才兼容旧调用按整目录写。
	// 批量改标签时是否「要动封面」：实写必须拿到真实字节；预检允许只传意图位。
	// 抽成包级函数便于单测（预检传 12MB base64 只为拿回“将会写入”不值当）。
	mux.HandleFunc("/api/tracks/tags/edit", RequireAuth(httpkit.Handle(s.tracksTagsEdit)))
	mux.HandleFunc("/api/album/tag/preview", RequireAuth(httpkit.Handle(s.albumTagPreview)))
}

// selectTagEditTargetsOrErr 只认曲库里真实存在的目录，杜绝传任意路径写盘。
func selectTagEditTargetsOrErr(req tagEditReq, repo library.TrackRepository) ([]model.Track, error) {
	dirNorm := filepath.Clean(req.dir)
	var targets []model.Track
	repo.Each(func(t model.Track) {
		if tagEditTargetSelected(t, dirNorm, req.idSet) {
			targets = append(targets, t.Clone())
		}
	})
	if len(targets) > 0 {
		return targets, nil
	}
	if req.idSet != nil {
		return nil, httpkit.NewHandlerError(404, "directory_tracks_not_found", "所选曲目不在该目录下（或目录不在曲库中）", nil)
	}
	return nil, httpkit.NewHandlerError(404, "directory_empty", "该目录下没有曲目（或目录不在曲库中）", nil)
}

func toAppTagEdit(req tagEditReq) app.TagEditRequest {
	out := app.TagEditRequest{
		Dir: req.dir, AlbumName: req.albumName, AlbumArtist: req.albumArtist,
		Artist: req.artist, Title: req.title, Track: req.track,
		Cover: req.cover, CoverIntent: req.coverIntent, DryRun: req.dryRun, IDSet: req.idSet,
	}
	if len(req.perTrack) > 0 {
		out.PerTrack = make(map[string]app.TagTrackEdit, len(req.perTrack))
		for id, ov := range req.perTrack {
			out.PerTrack[id] = app.TagTrackEdit{Title: ov.title, Track: ov.track}
		}
	}
	return out
}

func toLocalTagFail(f *app.TagEditFail) *tagEditFail {
	if f == nil {
		return nil
	}
	return &tagEditFail{code: f.Code, msg: f.Msg, params: f.Params}
}
