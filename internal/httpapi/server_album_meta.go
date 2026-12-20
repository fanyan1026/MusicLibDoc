package httpapi

// 专辑元数据编辑：整张改专辑名/专辑艺人/封面，叠加单曲级覆盖。
// 写入分两步——先写音频标签与曲库索引，再把 meta 迁到重算后的 album_id。

import (
	"net/http"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

// albumMetaEditReq 是一次专辑编辑的入参（已校验）。
type albumMetaEditReq struct {
	albumID     string
	albumName   string
	albumArtist string
	albumTracks []core.Obj
	overrides   map[string]core.Obj
	dryRun      bool
}

// albumMetaEditResult 汇总逐曲目写入的结果。
type albumMetaEditResult struct {
	recs            []core.Obj
	bases           []core.Obj
	failed          []string
	failedItems     []core.Obj
	tagsChanged     bool
	ovAlbumChanged  bool
	ovArtistChanged bool
}

func (s *Server) handleAlbumMetaEdit(w http.ResponseWriter, r *http.Request) {
	// 可能携带封面 data URL（12MB 原图 base64 后约 16MB），放宽请求体限额。
	body, ok := ReadBodyOrRejectLimit(w, r, MaxCoverBodyBytes)
	if !ok {
		return
	}
	req, ok := decodeAlbumMetaEdit(w, body)
	if !ok {
		return
	}
	res, ok := runAlbumMetaEdit(w, req)
	if !ok {
		return
	}
	// 预检（dry_run）只算出会改哪些曲目与失败原因，不写音频、不写曲库、不迁元数据。
	if !req.dryRun {
		// 专辑名 / 专辑艺人任一变化后按扫描口径整组重算 album_id（组内投票
		// 专辑艺人、整组共享一个 id），保持曲库分组与下一次扫描一致，避免
		// 混名卡 / 按演唱者裂卡。必须放在所有字段更新完之后：只用旧
		// artist_main 算会把新专辑艺人的正确 id 算错。
		// 只改标题/封面时不算：曲库可能因别名配置变化等原因与当前投票口径
		// 存在差异，这时重算只改到 recs、组内其余曲目留在旧 id，反而裂卡。
		if res.tagsChanged {
			recomputeAlbumIDsForRecs(jobs.TrackList(), res.recs)
		}
		if err := jobs.SaveTrackBatch(res.recs, res.bases); err != nil {
			WriteErrC(w, 500, "tags_saved_index_failed", "标签已写入，但曲库索引保存失败："+err.Error(), core.Obj{"detail": err.Error()})
			return
		}
		if !saveAlbumMetaAfterEdit(w, req, res, body) {
			return
		}
	}
	WriteJSON(w, 200, core.Obj{"ok": len(res.failed) == 0, "changed": len(res.recs), "failed": res.failed, "error_items": res.failedItems, "dry_run": req.dryRun})
}

// decodeAlbumMetaEdit 校验 album_id、长度上限，收集专辑曲目与单曲级覆盖。
func decodeAlbumMetaEdit(w http.ResponseWriter, body core.Obj) (albumMetaEditReq, bool) {
	req := albumMetaEditReq{albumID: core.Str(body["album_id"])}
	if req.albumID == "" {
		WriteErrC(w, 400, "missing_album_id", "缺少 album_id", nil)
		return req, false
	}
	req.albumName = strings.TrimSpace(core.Str(body["album_name"]))
	req.albumArtist = strings.TrimSpace(core.Str(body["album_artist"]))
	req.dryRun = core.Truthy(body["dry_run"])
	if len(req.albumName) > 200 || len(req.albumArtist) > 200 {
		WriteErrC(w, 400, "album_meta_too_long", "专辑名/专辑艺人过长", nil)
		return req, false
	}
	jobs.TrackEach(func(t core.Obj) {
		if core.Str(t["album_id"]) == req.albumID {
			req.albumTracks = append(req.albumTracks, t)
		}
	})
	if len(req.albumTracks) == 0 {
		WriteErrC(w, 404, "album_not_found_or_empty", "专辑不存在或没有曲目", nil)
		return req, false
	}
	// 单曲级覆盖：只改用户明确提交的曲目，未提交的曲目保持原样。
	req.overrides = map[string]core.Obj{}
	if raw, ok := body["tracks"].([]interface{}); ok {
		for _, x := range raw {
			m, _ := x.(map[string]interface{})
			if id := core.Str(m["id"]); id != "" {
				req.overrides[id] = core.Obj(m)
			}
		}
	}
	return req, true
}

func runAlbumMetaEdit(w http.ResponseWriter, req albumMetaEditReq) (albumMetaEditResult, bool) {
	// 选中封面到写库完成之间钉住缓存文件，避免并发手动 GC 把旧缓存删掉后
	// 曲库落库指向不存在的文件。SaveTrackBatch 在 handler 里，defer 到最后才 unpin。
	var pins tagPins
	defer pins.release()
	res := newAlbumMetaEditResult(len(req.albumTracks))
	for _, t := range req.albumTracks {
		res.collectOne(t, albumMetaOne(t, req), &pins)
	}
	return res, true
}

func newAlbumMetaEditResult(n int) albumMetaEditResult {
	return albumMetaEditResult{
		recs:        make([]core.Obj, 0, n),
		bases:       make([]core.Obj, 0, n),
		failed:      []string{},
		failedItems: []core.Obj{},
	}
}

// collectOne 把单首结果并入批次：失败记账、跳过不计数，只有真正写成功才累计
// 「专辑名/专辑艺人被单曲覆盖改掉」标志——预检与失败都不能动元数据判定。
func (res *albumMetaEditResult) collectOne(t core.Obj, out albumMetaOneOut, pins *tagPins) {
	pins.add(out.pin)
	if out.fail != nil {
		res.fail(t, out.fail)
		return
	}
	if out.skipped {
		return
	}
	res.tagsChanged = res.tagsChanged || out.tagsChanged
	res.ovAlbumChanged = res.ovAlbumChanged || out.ovAlbum
	res.ovArtistChanged = res.ovArtistChanged || out.ovArtist
	res.recs = append(res.recs, out.rec)
	res.bases = append(res.bases, t)
}

func (res *albumMetaEditResult) fail(t core.Obj, f *tagEditFail) {
	appendTagFail(&res.failed, &res.failedItems, t, f)
}

// albumMetaOneOut 是单首曲目一次编辑的结果：写出的 rec、需要 pin 的封面、
// 失败原因，以及「专辑名/专辑艺人是否被单曲覆盖改掉」。
type albumMetaOneOut struct {
	rec         core.Obj
	pin         func()
	fail        *tagEditFail
	skipped     bool
	tagsChanged bool
	ovAlbum     bool
	ovArtist    bool
}

func albumMetaOne(t core.Obj, req albumMetaEditReq) albumMetaOneOut {
	ov, hasOv := req.overrides[core.Str(t["id"])]
	updates, cover, ovAlbum, ovArtist, fail := albumMetaUpdates(t, ov, hasOv, req)
	if fail != nil {
		return albumMetaOneOut{fail: fail}
	}
	if len(updates) == 0 && len(cover) == 0 {
		return albumMetaOneOut{skipped: true}
	}
	path, fail := tagWriteTarget(t)
	if fail != nil {
		return albumMetaOneOut{fail: fail}
	}
	// 预检：与 /api/tracks/tags/edit 同口径——校验可写性并如实报失败，但不写盘。
	if req.dryRun {
		return albumMetaOneOut{rec: core.CopyObj(t), tagsChanged: updates["album"] != "" || updates["album_artist"] != "",
			ovAlbum: ovAlbum, ovArtist: ovArtist}
	}
	if fail := tagWriteTags(path, updates, cover); fail != nil {
		return albumMetaOneOut{fail: fail}
	}
	rec := core.CopyObj(t)
	var pin func()
	if len(cover) > 0 {
		var coverFail *tagEditFail
		rec, pin, coverFail = tagEditWriteCover(rec, path, cover)
		if coverFail != nil {
			return albumMetaOneOut{rec: rec, pin: pin, fail: coverFail}
		}
	}
	applyTagEditFields(rec, updates)
	return albumMetaOneOut{
		rec: rec, pin: pin,
		tagsChanged: updates["album"] != "" || updates["album_artist"] != "",
		ovAlbum:     ovAlbum, ovArtist: ovArtist,
	}
}

// albumMetaUpdates 汇总整张级参数与单曲级覆盖的改动，只记录真正变化的值。
// cover 为解码后的新封面（无改动时为空）。
func albumMetaUpdates(t core.Obj, ov core.Obj, hasOv bool, req albumMetaEditReq) (updates map[string]string, cover []byte, ovAlbum, ovArtist bool, fail *tagEditFail) {
	updates = map[string]string{}
	if req.albumName != "" && core.Str(t["album"]) != req.albumName {
		updates["album"] = req.albumName
	}
	if req.albumArtist != "" && core.Str(t["album_artist_tag"]) != req.albumArtist {
		updates["album_artist"] = req.albumArtist
	}
	if !hasOv {
		return updates, nil, false, false, nil
	}
	if v := strings.TrimSpace(core.Str(ov["title"])); v != "" && v != core.Str(t["title"]) {
		updates["title"] = v
	}
	if v := strings.TrimSpace(core.Str(ov["artist"])); v != "" && v != core.Str(t["artist"]) {
		updates["artist"] = v
	}
	if v := strings.TrimSpace(core.Str(ov["album"])); v != "" && v != core.Str(t["album"]) {
		updates["album"] = v
		ovAlbum = true
	}
	if v := strings.TrimSpace(core.Str(ov["album_artist"])); v != "" && v != core.Str(t["album_artist_tag"]) {
		updates["album_artist"] = v
		ovArtist = true
	}
	if v := strings.TrimSpace(core.Str(ov["track_no"])); v != "" && !sameTrackNo(core.Str(t["track_no"]), v) {
		updates["track"] = v
	}
	cover, fail = decodeCoverRaw(core.Str(ov["cover_data"]))
	return updates, cover, ovAlbum, ovArtist, fail
}

// applyTagEditFields 把标签改动回填到曲库记录，保持展示字段与扫描口径一致。
// 专辑级与目录级批量改标签共用这一份口径，避免两边字段回填慢慢跑偏。
func applyTagEditFields(rec core.Obj, updates map[string]string) {
	if v, ok := updates["album"]; ok {
		rec["album"] = v
		rec["album_name"] = scan.AlbumDisplayName(v, core.Str(rec["dir_album"]))
		rec["album_display"] = rec["album_name"]
		rec["is_single"] = false
	}
	if v, ok := updates["album_artist"]; ok {
		rec["album_artist_tag"] = v
		rec["album_artist"] = scan.ArtistMainOf(v)
	}
	if v, ok := updates["title"]; ok {
		rec["title"] = v
	}
	if v, ok := updates["artist"]; ok {
		applyTrackArtistFields(rec, v)
	}
	if v, ok := updates["track"]; ok {
		rec["track_no"] = v
	}
}

// saveAlbumMetaAfterEdit 把提交的人工值/锁定状态落盘，并在 album_id 重算后
// 把元数据迁到新 id。返回 false 表示已写出错误响应。
func saveAlbumMetaAfterEdit(w http.ResponseWriter, req albumMetaEditReq, res albumMetaEditResult, body core.Obj) bool {
	meta, oldMeta, metaChanged := buildAlbumMeta(req, body)
	// album_id 重算后元数据要跟着迁到新 id：主迁移目标（曲目最多的新 id）
	// 保存本次提交的完整元数据；其余新 id 至少补上专辑名（不写 manual/
	// state，保留被自动匹配处理的可能）；旧 id 若已无曲目归属则删除，
	// 避免幽灵卡按旧名显示。
	targetMetaID := albumMetaTargetID(res.recs, req.albumID)
	// 单曲 override 改了专辑名 / 专辑艺人，但 body 级参数为空时，metaChanged
	// 此前为 false：不写 meta + 旧 id 清零被删 → 新卡丢封面 / 平台 id / 锁定。
	// 另外 album_id 变了（recompute 产生新组）也必须跟着迁元数据。
	if targetMetaID != req.albumID {
		metaChanged = true
	}
	metaChanged = metaChanged || res.ovAlbumChanged || res.ovArtistChanged
	applyOverrideMetaFallback(meta, req, res, targetMetaID)
	if !metaChanged {
		return true
	}
	if len(meta) > 0 {
		if err := albummeta.SaveAlbumMeta(targetMetaID, meta); err != nil {
			WriteErrC(w, 500, "tags_saved_album_meta_failed", "标签已写入，但专辑元数据保存失败："+err.Error(), core.Obj{"detail": err.Error()})
			return false
		}
	}
	// 单曲级 override 造成多个新 id 时，主目标之外的组也要有元数据，
	// 否则裂出来的卡全是裸 id。
	saveExtraAlbumMetas(res.recs, targetMetaID, req.albumID)
	if targetMetaID != req.albumID {
		cleanupOldAlbumMeta(req.albumID, oldMeta)
	}
	return true
}

// buildAlbumMeta 取旧 meta 副本并按 body 级参数写入人工值、锁定状态。
// 只改单曲标题/演唱者时不动专辑元数据，避免凭空生成一条 review 状态。
func buildAlbumMeta(req albumMetaEditReq, body core.Obj) (meta, oldMeta core.Obj, changed bool) {
	metas := albummeta.LoadAlbumMeta()
	meta = core.Obj{}
	if m, ok := metas[req.albumID].(core.Obj); ok && m != nil {
		meta = core.CopyObj(m)
	}
	oldMeta = core.CopyObj(meta) // 拆分后旧卡保留的展示字段从这里取
	changed = req.albumName != "" || req.albumArtist != ""
	if req.albumName != "" {
		meta["name"] = req.albumName
		meta["manual"] = true
		meta["state"] = "auto"
	}
	if req.albumArtist != "" {
		meta["artist"] = req.albumArtist
		meta["manual"] = true
		meta["state"] = "auto"
	}
	if applyAlbumTagLock(meta, body) {
		changed = true
	}
	return meta, oldMeta, changed
}

// applyOverrideMetaFallback body 级参数为空、只有单曲覆盖改了专辑名/艺人时，
// 用目标专辑第一条曲目的展示值补上 meta，避免新卡名称/艺人变成空。
func applyOverrideMetaFallback(meta core.Obj, req albumMetaEditReq, res albumMetaEditResult, targetMetaID string) {
	if req.albumName == "" && res.ovAlbumChanged {
		if v := firstFieldForAlbum(res.recs, targetMetaID, "album_name"); v != "" {
			meta["name"] = v
		}
	}
	if req.albumArtist == "" && res.ovArtistChanged {
		if v := firstFieldForAlbum(res.recs, targetMetaID, "album_artist"); v != "" {
			meta["artist"] = v
		}
	}
}

// applyAlbumTagLock 处理 tag_locked 的三态：true 加锁、false 解锁、缺省不动。
func applyAlbumTagLock(meta core.Obj, body core.Obj) bool {
	locked, ok := body["tag_locked"].(bool)
	if !ok {
		return false
	}
	if locked {
		meta["tag_locked"] = true
		return true
	}
	if _, had := meta["tag_locked"]; had {
		delete(meta, "tag_locked")
		return true
	}
	return false
}

// albumMetaTargetID 取重算后曲目最多的新 album_id 作为主 meta 目标。
// 与 migrateAlbumMetaAfterReid 同口径：数量相同时按 id 字典序，
// 避免单曲 override 裂成两等份时主 meta 落到哪张不确定。
func albumMetaTargetID(recs []core.Obj, albumID string) string {
	counts := map[string]int{}
	for _, rec := range recs {
		counts[core.Str(rec["album_id"])]++
	}
	best, bestN := albumID, -1
	for id, n := range counts {
		if n > bestN || (n == bestN && id < best) {
			best, bestN = id, n
		}
	}
	return best
}

// firstFieldForAlbum 取目标专辑里第一条非空字段值，用作 meta 的兜底名称。
func firstFieldForAlbum(recs []core.Obj, albumID, field string) string {
	for _, rec := range recs {
		if core.Str(rec["album_id"]) != albumID {
			continue
		}
		if v := core.Str(rec[field]); v != "" {
			return v
		}
	}
	return ""
}

// saveExtraAlbumMetas 给主目标之外的裂卡补一条最小元数据（只写专辑名）。
func saveExtraAlbumMetas(recs []core.Obj, targetMetaID, oldID string) {
	seen := map[string]bool{targetMetaID: true, oldID: true}
	for _, rec := range recs {
		aid := core.Str(rec["album_id"])
		if aid == "" || seen[aid] {
			continue
		}
		seen[aid] = true
		extra := core.Obj{}
		if v := core.Str(rec["album_name"]); v != "" {
			extra["name"] = v
		}
		if len(extra) > 0 {
			if err := albummeta.SaveAlbumMeta(aid, extra); err != nil {
				Logf("WARN", "补齐专辑名失败 "+aid+"："+err.Error())
			}
		}
	}
}

// cleanupOldAlbumMeta 在 album_id 迁移后收拾旧 id：无曲目则删除，
// 仍有曲目则剥掉平台映射只留展示字段（版本对比会按旧专辑拉列表）。
func cleanupOldAlbumMeta(oldID string, oldMeta core.Obj) {
	remaining := 0
	jobs.TrackEach(func(t core.Obj) {
		if core.Str(t["album_id"]) == oldID {
			remaining++
		}
	})
	if remaining == 0 {
		if err := albummeta.DeleteAlbumMeta(oldID); err != nil {
			Logf("WARN", "清理旧专辑元数据失败 "+oldID+"："+err.Error())
		}
		return
	}
	if !albumMetaHasPlatform(oldMeta) {
		return
	}
	if stripped := albumMetaWithoutPlatform(oldMeta); len(stripped) > 0 {
		if err := albummeta.SaveAlbumMeta(oldID, stripped); err != nil {
			Logf("WARN", "Failed to clean up the old album platform mapping "+oldID+"："+err.Error())
		}
	}
}
