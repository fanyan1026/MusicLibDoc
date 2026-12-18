package httpapi

import (
	"encoding/base64"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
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
	params core.Obj
}

// tagEditResult 汇总一次批量改标签的结果。
type tagEditResult struct {
	recs          []core.Obj
	bases         []core.Obj
	failed        []string
	failedItems   []core.Obj
	changed       int
	total         int
	tagsChanged   bool
	artistChanged bool
}

func (s *Server) handleTracksTagsEdit(w http.ResponseWriter, r *http.Request) {
	// 可能携带封面 data URL（12MB 原图 base64 后约 16MB），放宽请求体限额。
	body, ok := ReadBodyOrRejectLimit(w, r, MaxCoverBodyBytes)
	if !ok {
		return
	}
	req, ok := decodeTagEdit(w, body)
	if !ok {
		return
	}
	res, ok := runTagEdit(w, req)
	if !ok {
		return
	}
	// 专辑名 / 专辑艺人任一变化后按扫描口径整组重算 album_id（组内投票
	// 专辑艺人、整组共享一个 id），保持曲库分组与下一次扫描一致；逐首拿
	// artist_main 计算会让合辑 / feat 专辑按演唱者裂成 N 张单曲卡。
	// 只改封面时不算：曲库可能因别名配置变化等原因与当前投票口径存在
	// 差异，这时重算只改到勾选曲目、同组其余曲目留在旧 id，反而裂卡。
	var reid map[string]map[string]bool
	if res.tagsChanged {
		reid = recomputeAlbumIDsForRecs(jobs.TrackList(), res.recs)
	}
	if !req.dryRun && len(res.recs) > 0 {
		if err := jobs.SaveTrackBatch(res.recs, res.bases); err != nil {
			WriteErrC(w, 500, "tags_saved_index_failed", "标签已写入，但曲库索引保存失败："+err.Error(), core.Obj{"detail": err.Error()})
			return
		}
		// 匹配元数据跟着 album_id 迁移：新卡保留旧卡的平台映射/锁定状态，
		// 旧 id 已无曲目归属则一并清理，避免幽灵专辑。
		migrateAlbumMetaAfterReid(reid, req.albumName, res.artistChanged, res.recs)
	}
	WriteJSON(w, 200, core.Obj{"ok": len(res.failed) == 0, "dir": req.dir, "count": res.total,
		"changed": res.changed, "failed": res.failed, "error_items": res.failedItems, "dry_run": req.dryRun})
}

// decodeTagEdit 解析并校验入参：封面归一化、勾选集合、空值/超长检查。
// 校验失败时已写出响应并返回 false。
func decodeTagEdit(w http.ResponseWriter, body core.Obj) (tagEditReq, bool) {
	req := tagEditReq{
		dir:         strings.TrimSpace(core.Str(body["dir"])),
		albumName:   strings.TrimSpace(core.Str(body["album_name"])),
		albumArtist: strings.TrimSpace(core.Str(body["album_artist"])),
		artist:      strings.TrimSpace(core.Str(body["artist"])), // 曲目演唱者，与专辑艺人分开
		title:       strings.TrimSpace(core.Str(body["title"])),
		track:       strings.TrimSpace(core.Str(body["track"])),
		dryRun:      core.Truthy(body["dry_run"]),
	}
	if req.dir == "" {
		WriteErrC(w, 400, "missing_dir_path", "缺少目录路径", nil)
		return req, false
	}
	// items 是逐首的标题/曲序覆盖：[{id, title, track}]。刮削预览每首建议不同，
	// 不能用一个公共 title/track 套整张。
	perTrack, ok := decodeTagPerTrack(w, body)
	if !ok {
		return req, false
	}
	req.perTrack = perTrack
	cover, ok := decodeCoverData(w, body)
	if !ok {
		return req, false
	}
	req.cover = cover
	if raw, has := body["ids"]; has {
		ids := core.ParseStringList(raw)
		if len(ids) == 0 {
			WriteErrC(w, 400, "no_tracks_selected", "未选择曲目", nil)
			return req, false
		}
		req.idSet = make(map[string]bool, len(ids))
		for _, id := range ids {
			req.idSet[id] = true
		}
	}
	// 预检只需要「会改封面」这个事实：前端不带 12MB 图的 base64（省请求体和解码），
	// 用 has_cover 表达意图；实写时仍然必须有真实字节，绝不允许只凭意图写空封面。
	req.coverIntent = tagEditCoverIntent(body, req.cover, req.dryRun)
	if req.albumName == "" && req.albumArtist == "" && req.artist == "" && req.title == "" && req.track == "" &&
		len(req.perTrack) == 0 && !req.coverIntent {
		WriteErrC(w, 400, "album_meta_empty", "专辑名、专辑艺人、演唱者、标题、曲序、封面至少提供一个", nil)
		return req, false
	}
	if len(req.albumName) > 200 || len(req.albumArtist) > 200 || len(req.artist) > 200 {
		WriteErrC(w, 400, "album_meta_too_long", "专辑名/专辑艺人/演唱者过长", nil)
		return req, false
	}
	if len(req.title) > 300 || len(req.track) > 32 {
		WriteErrC(w, 400, "album_meta_too_long", "标题/曲序过长", nil)
		return req, false
	}
	return req, true
}

// decodeTagPerTrack 解析 items 逐首覆盖（id → 标题/曲序）；超长时写出 400 并返回 false。
func decodeTagPerTrack(w http.ResponseWriter, body core.Obj) (map[string]tagTrackEdit, bool) {
	raw, has := body["items"]
	if !has {
		return nil, true
	}
	arr, ok := raw.([]interface{})
	if !ok {
		return nil, true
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
			WriteErrC(w, 400, "album_meta_too_long", "标题/曲序过长", nil)
			return nil, false
		}
		if ov.title != "" || ov.track != "" {
			perTrack[id] = ov
		}
	}
	return perTrack, true
}

// decodeCoverData 解码请求体里的可选统一封面；空串表示不改封面。
func decodeCoverData(w http.ResponseWriter, body core.Obj) ([]byte, bool) {
	b, fail := decodeCoverRaw(core.Str(body["cover_data"]))
	if fail != nil {
		WriteErrC(w, 400, fail.code, fail.msg, fail.params)
		return nil, false
	}
	return b, true
}

// decodeCoverRaw 解码 data URL 或裸 base64 封面并归一化。raw 为空返回 (nil,nil)；
// 失败返回带错误码的 tagEditFail，由调用方决定是回 400 还是记进 error_items。
func decodeCoverRaw(raw string) ([]byte, *tagEditFail) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if i := strings.Index(raw, ","); strings.HasPrefix(raw, "data:") && i >= 0 {
		raw = raw[i+1:]
	}
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return nil, &tagEditFail{code: "cover_invalid_base64", msg: "封面数据不是有效的 base64"}
	}
	if len(b) == 0 || len(b) > media.CoverEmbedMax {
		return nil, &tagEditFail{code: "cover_empty", msg: "封面为空或超过大小上限"}
	}
	norm, _, err := media.NormalizeCoverForEmbedding(b)
	if err != nil {
		return nil, &tagEditFail{code: "cover_unrecognized", msg: "封面无法识别 " + err.Error(),
			params: core.Obj{"detail": err.Error(), "detail_code": "cover_decode_failed"}}
	}
	return norm, nil
}

// runTagEdit 选定目标曲目并逐首应用；目录不在曲库 / 勾选曲目不在目录下时直接返回。
func runTagEdit(w http.ResponseWriter, req tagEditReq) (tagEditResult, bool) {
	targets, ok := selectTagEditTargetsOrFail(w, req)
	if !ok {
		return tagEditResult{}, false
	}
	// 选中封面到写库完成之间钉住缓存文件（SaveTrackBatch 在 handler 末尾）。
	var pins tagPins
	defer pins.release()
	res := newTagEditResult(len(targets))
	for _, t := range targets {
		rec, pin, fail, skipped := tagEditOne(t, req)
		res.collectOne(t, rec, pin, fail, skipped, &pins)
	}
	return res, true
}

// selectTagEditTargetsOrFail 只认曲库里真实存在的目录，杜绝传任意路径写盘；
// 传了 ids 时再按勾选集合过滤。一个目标都没有时直接写出 404。
func selectTagEditTargetsOrFail(w http.ResponseWriter, req tagEditReq) ([]core.Obj, bool) {
	targets := selectTagEditTargets(jobs.TrackList(), filepath.Clean(req.dir), req.idSet)
	if len(targets) > 0 {
		return targets, true
	}
	if req.idSet != nil {
		WriteErrC(w, 404, "directory_tracks_not_found", "所选曲目不在该目录下（或目录不在曲库中）", nil)
	} else {
		WriteErrC(w, 404, "directory_empty", "该目录下没有曲目（或目录不在曲库中）", nil)
	}
	return nil, false
}

func newTagEditResult(n int) tagEditResult {
	return tagEditResult{
		recs:        make([]core.Obj, 0, n),
		bases:       make([]core.Obj, 0, n),
		failed:      []string{},
		failedItems: []core.Obj{},
		total:       n,
	}
}

// collectOne 把单首处理结果并入批次：失败记账、跳过两项都不计数，只有真正
// 写成功的曲目才更新「是否改了专辑字段」标志，供 handler 决定整组重算 album_id。
func (res *tagEditResult) collectOne(t, rec core.Obj, pin func(), fail *tagEditFail, skipped bool, pins *tagPins) {
	pins.add(pin)
	if fail != nil {
		res.fail(t, fail)
		return
	}
	if skipped {
		return
	}
	if core.Str(rec["album"]) != core.Str(t["album"]) {
		res.tagsChanged = true
	}
	if core.Str(rec["album_artist_tag"]) != core.Str(t["album_artist_tag"]) {
		res.tagsChanged = true
		res.artistChanged = true
	}
	res.recs = append(res.recs, rec)
	res.bases = append(res.bases, t)
	res.changed++
}

func (res *tagEditResult) fail(t core.Obj, f *tagEditFail) {
	appendTagFail(&res.failed, &res.failedItems, t, f)
}

// tagPins 收集本批「封面缓存文件」的 pin，统一在写库完成后解锁。
// 失败路径也必须解锁，否则缓存文件被永久钉住，手动 GC 再也删不掉。
type tagPins []func()

func (p *tagPins) add(pin func()) {
	if pin != nil {
		*p = append(*p, pin)
	}
}

func (p tagPins) release() {
	for _, unpin := range p {
		unpin()
	}
}

// appendTagFail 记录单首失败：中文说明进 failed，结构化条目进 error_items。
func appendTagFail(failed *[]string, items *[]core.Obj, t core.Obj, f *tagEditFail) {
	name := core.Str(t["name"])
	p := core.Obj{"name": name}
	for k, v := range f.params {
		p[k] = v
	}
	*failed = append(*failed, name+"："+f.msg)
	*items = append(*items, core.Obj{
		"error_code": f.code, "params": p, "error": name + "：" + f.msg,
	})
}

// tagWriteTarget 校验曲目可写并返回音频路径。预检（dry-run）也要如实报出
// 这两类失败：否则预检通过、实写却跳过，对用户的承诺对不上。
// 除格式可写外，路径必须落在授权音乐目录内（库内软链专辑按逻辑路径兜底），
// 防止残留/伪造记录把标签写到配置根之外的软链目标。
func tagWriteTarget(t core.Obj) (string, *tagEditFail) {
	if b, _ := t["tag_writable"].(bool); !b {
		return "", &tagEditFail{code: "tags_unsupported_format", msg: "该格式不支持写标签"}
	}
	path := core.Str(t["path"])
	if path == "" {
		return "", &tagEditFail{code: "path_empty", msg: "路径为空"}
	}
	dirs := core.ParseStringList(store.LoadConfig()["music_dirs"])
	if !store.SafeInsideLoose(path, dirs) {
		return "", &tagEditFail{code: "path_outside_library", msg: "曲目路径不在音乐目录内"}
	}
	return path, nil
}

// tagWriteTags 写文本标签与内嵌封面（media 层做 staging + 校验 + rename）。
// 文本与封面必须同一次调用写入：分开写会让 WAV/FLAC 被重写两遍，中途失败
// 会留下「标签已改、封面没写」的半成品。
func tagWriteTags(path string, updates map[string]string, cover []byte) *tagEditFail {
	if err := media.WriteAudioTagsWithCover(path, updates, cover, nil, false); err != nil {
		return &tagEditFail{code: "tag_write_failed", msg: "写标签失败 " + err.Error(), params: tagDetail(err)}
	}
	return nil
}

// tagEditOne 处理单首曲目：算出改动 → 校验可写 → 写封面缓存 → 写标签 → 回填字段。
// skipped=true 表示这首不需要动；pin 非空时由调用方在写库后统一解锁缓存文件。
// 封面缓存必须先于音频写入：如果先改音频、后写缓存失败，音频文件已被改动，
// 但接口会失败且索引不更新，磁盘与曲库索引出现不一致。先写缓存即使随后
// 音频写入失败，也只会留下可被 GC 回收的未引用缓存文件。
func tagEditOne(t core.Obj, req tagEditReq) (rec core.Obj, pin func(), fail *tagEditFail, skipped bool) {
	updates := tagEditUpdates(t, req)
	// 没有文本改动也没有封面时跳过；只有封面时仍逐首写内嵌封面。
	// 预检时 coverIntent 里可能只有 has_cover 意图（没有真实字节），也要如实计入。
	if len(updates) == 0 && !req.coverIntent {
		return nil, nil, nil, true
	}
	path, fail := tagWriteTarget(t)
	if fail != nil {
		return nil, nil, fail, false
	}
	if req.dryRun {
		return nil, nil, nil, false
	}
	rec = core.CopyObj(t)
	if len(req.cover) > 0 {
		var coverFail *tagEditFail
		rec, pin, coverFail = tagEditWriteCover(rec, path, req.cover)
		if coverFail != nil {
			return rec, pin, coverFail, false
		}
	}
	if fail := tagWriteTags(path, updates, req.cover); fail != nil {
		if pin != nil {
			pin()
		}
		return nil, nil, fail, false
	}
	applyTagEditFields(rec, updates)
	return rec, pin, nil, false
}

// tagEditUpdates 只收集真正变化的文本字段，避免无改动也逐首写盘。
// title/track 支持两种来源：公共字段（单曲标签弹窗）与 items 逐首覆盖（刮削预览）。
func tagEditUpdates(t core.Obj, req tagEditReq) map[string]string {
	updates := map[string]string{}
	if req.albumName != "" && core.Str(t["album"]) != req.albumName {
		updates["album"] = req.albumName
	}
	if req.albumArtist != "" && core.Str(t["album_artist_tag"]) != req.albumArtist {
		updates["album_artist"] = req.albumArtist
	}
	if req.artist != "" && core.Str(t["artist"]) != req.artist {
		updates["artist"] = req.artist
	}
	title, track := req.title, req.track
	if ov, ok := req.perTrack[core.Str(t["id"])]; ok {
		if ov.title != "" {
			title = ov.title
		}
		if ov.track != "" {
			track = ov.track
		}
	}
	if title != "" && core.Str(t["title"]) != title {
		updates["title"] = title
	}
	if track != "" && !sameTrackNo(core.Str(t["track_no"]), track) {
		updates["track"] = track
	}
	return updates
}

// sameTrackNo 比较曲序：标签里可能存成 "01"，平台建议 / 库里是 "1"，
// 数字等价就视为相同，否则「按预览写入」会把同一首反复判成改动。
func sameTrackNo(a, b string) bool {
	a, b = strings.TrimSpace(a), strings.TrimSpace(b)
	if a == b {
		return true
	}
	ai, aerr := strconv.Atoi(a)
	bi, berr := strconv.Atoi(b)
	return aerr == nil && berr == nil && ai == bi
}

// tagEditWriteCover 写内嵌封面并回填缓存路径。
// 新封面写入前先清掉旧引用：缓存写失败或 pin 失败时 rec 不能还留着旧
// cover_embedded_path / cover_hash / cover_embedded，否则页面继续指向旧图
// （旧缓存被 GC 后 404），CoverFromEmbedded 还会从旧 base64 回退。
// 只在 pin 成功后才写回新路径，与专辑级编辑一致。
func tagEditWriteCover(rec core.Obj, path string, cover []byte) (core.Obj, func(), *tagEditFail) {
	delete(rec, "cover_embedded_path")
	delete(rec, "cover_hash")
	delete(rec, "cover_embedded")
	coverPath, coverBytes := scan.PickEmbeddedCover(path, cover)
	if coverPath == "" {
		return rec, nil, nil
	}
	if len(coverBytes) > 0 {
		if werr := media.WriteCoverFileAtomic(coverPath, coverBytes); werr != nil {
			return rec, nil, &tagEditFail{code: "cover_cache_write_failed", msg: "封面缓存写入失败 " + werr.Error(),
				params: core.Obj{"detail": werr.Error(), "detail_code": "cover_cache_write_io"}}
		}
	}
	unpin := media.PinCoverPath(coverPath)
	if unpin == nil {
		return rec, nil, &tagEditFail{code: "cover_cache_missing", msg: "封面缓存文件已丢失，请重试"}
	}
	rec["cover_embedded_path"] = coverPath
	rec["cover_hash"] = scan.CoverHashOfPath(coverPath)
	return rec, unpin, nil
}

func (s *Server) handleAlbumTagPreview(w http.ResponseWriter, r *http.Request) {
	albumID := r.URL.Query().Get("album_id")
	if albumID == "" {
		WriteErrC(w, 400, "missing_album_id", "缺少 album_id", nil)
		return
	}
	var tracks []core.Obj
	jobs.TrackEach(func(t core.Obj) {
		if core.Str(t["album_id"]) == albumID {
			tracks = append(tracks, t)
		}
	})
	if len(tracks) == 0 {
		WriteErrC(w, 404, "album_not_found_or_empty", "专辑不存在或没有曲目", nil)
		return
	}
	metas := albummeta.LoadAlbumMeta()
	meta := core.Obj{}
	if m, ok := metas[albumID].(core.Obj); ok && m != nil {
		meta = core.CopyObj(m)
	}
	name := core.Str(meta["name"])
	if name == "" {
		name = core.Str(tracks[0]["album_name"])
	}
	artist := core.Str(meta["artist"])
	if artist == "" {
		artist = core.Str(tracks[0]["album_artist"])
	}
	slots, kind := albummeta.TrackSlotMap(tracks, meta)
	views := make([]interface{}, 0, len(tracks))
	for _, t := range tracks {
		item := core.Obj{
			"id":       core.Str(t["id"]),
			"name":     core.Str(t["name"]),
			"title":    core.Str(t["title"]),
			"artist":   core.Str(t["artist"]),
			"track_no": core.Str(t["track_no"]),
		}
		if s, ok := slots[core.Str(t["id"])]; ok {
			item["suggest_no"] = core.NumOr(s["no"], 0)
			item["suggest_title"] = core.Str(s["title"])
			item["match"] = core.Str(s["how"])
		}
		views = append(views, item)
	}
	WriteJSON(w, 200, core.Obj{
		"ok": true, "album_id": albumID, "matched": kind != "no_songs", "kind": kind,
		"album": core.Obj{"name": name, "artist": artist,
			"year": core.NumOr(meta["year"], 0), "source": core.Str(meta["source"]),
			"id": core.Str(meta["id"])},
		"tracks": views,
	})
}

// registerAlbumEditRoutes routes: 专辑与曲目的标签/封面写入（含预检）。
func (s *Server) registerAlbumEditRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/album/meta/edit", RequireAuth(s.handleAlbumMetaEdit))
	// 目录视图专属：按勾选曲目批量写 album / album_artist 标签，可选统一替换内嵌封面。
	// 与 album/meta/edit 的区别是按 album_dir 取曲目，不走 album_id 归并，
	// 因此同名多版本/被并到一张卡的专辑也能按各自文件夹分别写。
	// ids 是右侧勾选集合：给了就只写这些曲目，且每首仍必须落在 dir（含子目录）内，
	// 防止伪造 id 越过目录边界写别的文件夹；不给 ids 才兼容旧调用按整目录写。
	// 批量改标签时是否「要动封面」：实写必须拿到真实字节；预检允许只传意图位。
	// 抽成包级函数便于单测（预检传 12MB base64 只为拿回“将会写入”不值当）。
	mux.HandleFunc("/api/tracks/tags/edit", RequireAuth(s.handleTracksTagsEdit))
	mux.HandleFunc("/api/album/tag/preview", RequireAuth(s.handleAlbumTagPreview))
}
