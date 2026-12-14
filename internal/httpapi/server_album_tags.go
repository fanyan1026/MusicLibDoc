package httpapi

import (
	"encoding/base64"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

func handleTracksTagsEdit(w http.ResponseWriter, r *http.Request) {
	// 可能携带封面 data URL（12MB 原图 base64 后约 16MB），放宽请求体限额。
	body, ok := ReadBodyOrRejectLimit(w, r, MaxCoverBodyBytes)
	if !ok {
		return
	}
	dir := strings.TrimSpace(core.Str(body["dir"]))
	albumName := strings.TrimSpace(core.Str(body["album_name"]))
	albumArtist := strings.TrimSpace(core.Str(body["album_artist"]))
	artist := strings.TrimSpace(core.Str(body["artist"])) // 曲目演唱者（artist），与专辑艺人分开
	if dir == "" {
		WriteErrC(w, 400, "missing_dir_path", "缺少目录路径", nil)
		return
	}
	// 可选统一封面：data URL 或裸 base64，解码后归一化；空串视为不改动封面。
	var cover []byte
	if raw := strings.TrimSpace(core.Str(body["cover_data"])); raw != "" {
		if i := strings.Index(raw, ","); strings.HasPrefix(raw, "data:") && i >= 0 {
			raw = raw[i+1:]
		}
		b, err := base64.StdEncoding.DecodeString(raw)
		if err != nil {
			WriteErrC(w, 400, "cover_invalid_base64", "封面数据不是有效的 base64", nil)
			return
		}
		if len(b) == 0 || len(b) > media.CoverEmbedMax {
			WriteErrC(w, 400, "cover_empty", "封面为空或超过大小上限", nil)
			return
		}
		norm, _, err := media.NormalizeCoverForEmbedding(b)
		if err != nil {
			err = core.NewDetailError("cover_decode_failed", err, core.Obj{"detail": err.Error()})
			WriteErrC(w, 400, "cover_unrecognized", "封面无法识别 "+err.Error(), causeDetail(err))
			return
		}
		cover = norm
	}
	var idSet map[string]bool
	if raw, has := body["ids"]; has {
		ids := core.ParseStringList(raw)
		if len(ids) == 0 {
			WriteErrC(w, 400, "no_tracks_selected", "未选择曲目", nil)
			return
		}
		idSet = make(map[string]bool, len(ids))
		for _, id := range ids {
			idSet[id] = true
		}
	}
	dryRun := core.Truthy(body["dry_run"])
	// 预检只需要「会改封面」这个事实：前端不带 12MB 图的 base64（省请求体和解码），
	// 用 has_cover 表达意图；实写时仍然必须有真实字节，绝不允许只凭意图写空封面。
	coverIntent := tagEditCoverIntent(body, cover, dryRun)
	if albumName == "" && albumArtist == "" && artist == "" && !coverIntent {
		WriteErrC(w, 400, "album_meta_empty", "专辑名、专辑艺人、演唱者、封面至少提供一个", nil)
		return
	}
	if len(albumName) > 200 || len(albumArtist) > 200 || len(artist) > 200 {
		WriteErrC(w, 400, "album_meta_too_long", "专辑名/专辑艺人/演唱者过长", nil)
		return
	}
	dirNorm := filepath.Clean(dir)
	// 只认曲库里真实存在的目录，杜绝传任意路径写盘；传了 ids 时再按勾选集合过滤。
	targets := selectTagEditTargets(jobs.TrackList(), dirNorm, idSet)
	if len(targets) == 0 {
		if idSet != nil {
			WriteErrC(w, 404, "directory_tracks_not_found", "所选曲目不在该目录下（或目录不在曲库中）", nil)
		} else {
			WriteErrC(w, 404, "directory_empty", "该目录下没有曲目（或目录不在曲库中）", nil)
		}
		return
	}
	recs := make([]core.Obj, 0, len(targets))
	bases := make([]core.Obj, 0, len(targets))
	failed := []string{}
	failedItems := []core.Obj{}
	fail := func(t core.Obj, code, msg string, params core.Obj) {
		name := core.Str(t["name"])
		p := core.Obj{"name": name}
		for k, v := range params {
			p[k] = v
		}
		failed = append(failed, name+"："+msg)
		failedItems = append(failedItems, core.Obj{
			"error_code": code, "params": p, "error": name + "：" + msg,
		})
	}
	// 选中封面到写库完成之间钉住缓存文件（同上，SaveTrackBatch 在函数末尾）。
	coverPins := []func(){}
	defer func() {
		for _, unpin := range coverPins {
			unpin()
		}
	}()
	changed := 0
	tagsChanged := false
	artistChanged := false
	for _, t := range targets {
		updates := map[string]string{}
		if albumName != "" && core.Str(t["album"]) != albumName {
			updates["album"] = albumName
		}
		if albumArtist != "" && core.Str(t["album_artist_tag"]) != albumArtist {
			updates["album_artist"] = albumArtist
		}
		if artist != "" && core.Str(t["artist"]) != artist {
			updates["artist"] = artist
		}
		// 没有文本改动也没有封面时跳过；只有封面时仍逐首写内嵌封面。
		// 预检时 coverIntent 里可能只有 has_cover 意图（没有真实字节），也要如实计入。
		if len(updates) == 0 && !coverIntent {
			continue
		}
		// 不可写/无路径的曲目在 dry-run 也要计入 failed：预检的职责就是
		// 真实预告「哪些会失败」，否则预检通过、实写却跳过，承诺对不上。
		if b, _ := t["tag_writable"].(bool); !b {
			fail(t, "tags_unsupported_format", "该格式不支持写标签", nil)
			continue
		}
		path := core.Str(t["path"])
		if path == "" {
			fail(t, "path_empty", "路径为空", nil)
			continue
		}
		if dryRun {
			changed++
			continue
		}
		if err := media.WriteAudioTagsWithCover(path, updates, cover, nil, false); err != nil {
			fail(t, "tag_write_failed", "写标签失败 "+err.Error(), tagDetail(err))
			continue
		}
		rec := core.CopyObj(t)
		if len(cover) > 0 {
			// 新封面写入前先清掉旧引用：缓存写失败或 pin 失败时 rec 不能
			// 还留着旧 cover_embedded_path / cover_hash / cover_embedded，
			// 否则页面继续指向旧图（旧缓存被 GC 后 404），CoverFromEmbedded
			// 还会从旧 base64 回退。只在 pin 成功后才写回新路径。
			delete(rec, "cover_embedded_path")
			delete(rec, "cover_hash")
			delete(rec, "cover_embedded")
			// 与专辑级编辑一致：回填封面缓存路径并落盘 sidecar，封面立即在界面生效。
			// 写入失败时不回填，避免曲库指向不存在文件导致封面 404。
			coverPath, coverBytes := scan.PickEmbeddedCover(path, cover)
			if coverPath != "" {
				if len(coverBytes) > 0 {
					if werr := media.WriteCoverFileAtomic(coverPath, coverBytes); werr != nil {
						fail(t, "cover_cache_write_failed", "封面缓存写入失败 "+werr.Error(), core.Obj{"detail": werr.Error(), "detail_code": "cover_cache_write_io"})
						coverPath = ""
					}
				}
				if coverPath != "" {
					if unpin := media.PinCoverPath(coverPath); unpin != nil {
						coverPins = append(coverPins, unpin)
						rec["cover_embedded_path"] = coverPath
						rec["cover_hash"] = scan.CoverHashOfPath(coverPath)
					} else {
						fail(t, "cover_cache_missing", "封面缓存文件已丢失，请重试", nil)
					}
				}
			}
		}
		if v, ok := updates["album"]; ok {
			tagsChanged = true
			rec["album"] = v
			rec["album_name"] = scan.AlbumDisplayName(v, core.Str(rec["dir_album"]))
			rec["album_display"] = rec["album_name"]
			rec["is_single"] = false
		}
		if v, ok := updates["album_artist"]; ok {
			tagsChanged = true
			artistChanged = true
			rec["album_artist_tag"] = v
			rec["album_artist"] = scan.ArtistMainOf(v)
		}
		if v, ok := updates["artist"]; ok {
			applyTrackArtistFields(rec, v)
		}
		recs = append(recs, rec)
		bases = append(bases, t)
		changed++
	}
	// 专辑名 / 专辑艺人任一变化后按扫描口径整组重算 album_id（组内投票
	// 专辑艺人、整组共享一个 id），保持曲库分组与下一次扫描一致；逐首拿
	// artist_main 计算会让合辑 / feat 专辑按演唱者裂成 N 张单曲卡。
	// 只改封面时不算：曲库可能因别名配置变化等原因与当前投票口径存在
	// 差异，这时重算只改到勾选曲目、同组其余曲目留在旧 id，反而裂卡。
	var reid map[string]map[string]bool
	if tagsChanged {
		reid = recomputeAlbumIDsForRecs(jobs.TrackList(), recs)
	}
	if !dryRun && len(recs) > 0 {
		if err := jobs.SaveTrackBatch(recs, bases); err != nil {
			WriteErrC(w, 500, "tags_saved_index_failed", "标签已写入，但曲库索引保存失败："+err.Error(), core.Obj{"detail": err.Error()})
			return
		}
		// 匹配元数据跟着 album_id 迁移：新卡保留旧卡的平台映射/锁定状态，
		// 旧 id 若已无曲目归属则一并清理，避免幽灵专辑。
		migrateAlbumMetaAfterReid(reid, core.Str(body["album_name"]), artistChanged, recs)
	}
	WriteJSON(w, 200, core.Obj{"ok": true, "dir": dir, "count": len(targets), "changed": changed, "failed": failed, "error_items": failedItems, "dry_run": dryRun})
}

func handleAlbumTagPreview(w http.ResponseWriter, r *http.Request) {
	albumID := r.URL.Query().Get("album_id")
	if albumID == "" {
		WriteErrC(w, 400, "missing_album_id", "缺少 album_id", nil)
		return
	}
	var tracks []core.Obj
	for _, t := range jobs.TrackList() {
		if core.Str(t["album_id"]) == albumID {
			tracks = append(tracks, t)
		}
	}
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
