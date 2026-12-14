package httpapi

import (
	"encoding/base64"
	"net/http"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

func handleAlbumMetaEdit(w http.ResponseWriter, r *http.Request) {
	// 可能携带封面 data URL（12MB 原图 base64 后约 16MB），放宽请求体限额。
	body, ok := ReadBodyOrRejectLimit(w, r, MaxCoverBodyBytes)
	if !ok {
		return
	}
	albumID := core.Str(body["album_id"])
	if albumID == "" {
		WriteErrC(w, 400, "missing_album_id", "缺少 album_id", nil)
		return
	}
	albumName := strings.TrimSpace(core.Str(body["album_name"]))
	albumArtist := strings.TrimSpace(core.Str(body["album_artist"]))
	if len(albumName) > 200 || len(albumArtist) > 200 {
		WriteErrC(w, 400, "album_meta_too_long", "专辑名/专辑艺人过长", nil)
		return
	}
	var albumTracks []core.Obj
	for _, t := range jobs.TrackList() {
		if core.Str(t["album_id"]) == albumID {
			albumTracks = append(albumTracks, t)
		}
	}
	if len(albumTracks) == 0 {
		WriteErrC(w, 404, "album_not_found_or_empty", "专辑不存在或没有曲目", nil)
		return
	}
	// 单曲级覆盖：只改用户明确提交的曲目，未提交的曲目保持原样。
	overrides := map[string]core.Obj{}
	if raw, ok := body["tracks"].([]interface{}); ok {
		for _, x := range raw {
			m, _ := x.(map[string]interface{})
			id := core.Str(m["id"])
			if id != "" {
				overrides[id] = core.Obj(m)
			}
		}
	}
	recs := make([]core.Obj, 0, len(albumTracks))
	bases := make([]core.Obj, 0, len(albumTracks))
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
	// 选中封面到写库完成之间钉住缓存文件，避免并发手动 GC 把旧缓存删掉后
	// 曲库落库指向不存在的文件。SaveTrackBatch 在函数末尾，defer 到最后才 unpin。
	coverPins := []func(){}
	defer func() {
		for _, unpin := range coverPins {
			unpin()
		}
	}()
	tagsChanged := false
	overrideAlbumChanged, overrideArtistChanged := false, false
	for _, t := range albumTracks {
		updates := map[string]string{}
		var cover []byte
		overrideAlbum, overrideArtist := false, false
		if albumName != "" && core.Str(t["album"]) != albumName {
			updates["album"] = albumName
		}
		if albumArtist != "" && core.Str(t["album_artist_tag"]) != albumArtist {
			updates["album_artist"] = albumArtist
		}
		if ov, ok := overrides[core.Str(t["id"])]; ok {
			if v := strings.TrimSpace(core.Str(ov["title"])); v != "" && v != core.Str(t["title"]) {
				updates["title"] = v
			}
			if v := strings.TrimSpace(core.Str(ov["artist"])); v != "" && v != core.Str(t["artist"]) {
				updates["artist"] = v
			}
			if v := strings.TrimSpace(core.Str(ov["album"])); v != "" && v != core.Str(t["album"]) {
				updates["album"] = v
				overrideAlbum = true
			}
			if v := strings.TrimSpace(core.Str(ov["album_artist"])); v != "" && v != core.Str(t["album_artist_tag"]) {
				updates["album_artist"] = v
				overrideArtist = true
			}
			if v := strings.TrimSpace(core.Str(ov["track_no"])); v != "" && v != core.Str(t["track_no"]) {
				updates["track"] = v
			}
			if raw := strings.TrimSpace(core.Str(ov["cover_data"])); raw != "" {
				if i := strings.Index(raw, ","); strings.HasPrefix(raw, "data:") && i >= 0 {
					raw = raw[i+1:]
				}
				b, err := base64.StdEncoding.DecodeString(raw)
				if err != nil {
					fail(t, "cover_invalid_base64", "封面数据不是有效的 base64", nil)
					continue
				}
				if len(b) == 0 || len(b) > media.CoverEmbedMax {
					fail(t, "cover_empty", "封面为空或超过大小上限", nil)
					continue
				}
				norm, _, err := media.NormalizeCoverForEmbedding(b)
				if err != nil {
					fail(t, "cover_unrecognized", "封面无法识别 "+err.Error(), core.Obj{"detail": err.Error(), "detail_code": "cover_decode_failed"})
					continue
				}
				cover = norm
			}
		}
		if len(updates) == 0 && len(cover) == 0 {
			continue
		}
		if b, _ := t["tag_writable"].(bool); !b {
			fail(t, "tags_unsupported_format", "该格式不支持写标签", nil)
			continue
		}
		path := core.Str(t["path"])
		if path == "" {
			fail(t, "path_empty", "路径为空", nil)
			continue
		}
		// 写标签由 media 层做 staging + 校验 + rename，不再额外留底。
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
			coverPath, coverBytes := scan.PickEmbeddedCover(path, cover)
			if coverPath != "" {
				if len(coverBytes) > 0 {
					if werr := media.WriteCoverFileAtomic(coverPath, coverBytes); werr != nil {
						// 缓存没写成功就不能把曲库指向不存在的文件，否则封面必然 404。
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
			rec["album_artist_tag"] = v
			rec["album_artist"] = scan.ArtistMainOf(v)
		}
		if v, ok := updates["title"]; ok {
			rec["title"] = v
		}
		if v, ok := updates["artist"]; ok {
			rec["artist"] = v
			rec["artist_main"] = scan.ArtistMainOf(v)
			rec["artist_feat"] = core.ToAnySlice(scan.ArtistFeatOf(v))
		}
		if v, ok := updates["track"]; ok {
			rec["track_no"] = v
		}
		// 只在实际写成功后才记入 override 标志，预检/failed 不动元数据。
		overrideAlbumChanged = overrideAlbumChanged || overrideAlbum
		overrideArtistChanged = overrideArtistChanged || overrideArtist
		recs = append(recs, rec)
		bases = append(bases, t)
	}
	// 专辑名 / 专辑艺人任一变化后按扫描口径整组重算 album_id（组内投票
	// 专辑艺人、整组共享一个 id），保持曲库分组与下一次扫描一致，避免
	// 混名卡 / 按演唱者裂卡。必须放在所有字段更新完之后：只用旧
	// artist_main 算会把新专辑艺人的正确 id 算错。
	// 只改标题/封面时不算：曲库可能因别名配置变化等原因与当前投票口径
	// 存在差异，这时重算只改到 recs、组内其余曲目留在旧 id，反而裂卡。
	if tagsChanged {
		recomputeAlbumIDsForRecs(jobs.TrackList(), recs)
	}
	if err := jobs.SaveTrackBatch(recs, bases); err != nil {
		WriteErrC(w, 500, "tags_saved_index_failed", "标签已写入，但曲库索引保存失败："+err.Error(), core.Obj{"detail": err.Error()})
		return
	}
	// 保存人工值并记录锁定：后续自动刮削看到 tag_locked 会跳过这张专辑。
	// 只改单曲标题/演唱者时不动专辑元数据，避免凭空生成一条 review 状态。
	metaChanged := albumName != "" || albumArtist != ""
	metas := albummeta.LoadAlbumMeta()
	var meta core.Obj
	if m, ok := metas[albumID].(core.Obj); ok && m != nil {
		meta = core.CopyObj(m)
	} else {
		meta = core.Obj{}
	}
	oldMeta := core.CopyObj(meta) // 拆分后旧卡保留的展示字段从这里取
	if albumName != "" {
		meta["name"] = albumName
		meta["manual"] = true
		meta["state"] = "auto"
	}
	if albumArtist != "" {
		meta["artist"] = albumArtist
		meta["manual"] = true
		meta["state"] = "auto"
	}
	if locked, ok := body["tag_locked"].(bool); ok {
		if locked {
			meta["tag_locked"] = true
			metaChanged = true
		} else {
			if _, had := meta["tag_locked"]; had {
				delete(meta, "tag_locked")
				metaChanged = true
			}
		}
	}
	// album_id 重算后元数据要跟着迁到新 id：主迁移目标（曲目最多的新 id）
	// 保存本次提交的完整元数据；其余新 id 至少补上专辑名（不写 manual/
	// state，保留被自动匹配处理的可能）；旧 id 若已无曲目归属则删除，
	// 避免幽灵卡按旧名显示。
	targetMetaID := albumID
	{
		counts := map[string]int{}
		for _, rec := range recs {
			counts[core.Str(rec["album_id"])]++
		}
		// 与 migrateAlbumMetaAfterReid 同口径：数量相同时按 id 字典序，
		// 避免单曲 override 裂成两等份时主 meta 落到哪张不确定。
		best, bestN := albumID, -1
		for id, n := range counts {
			if n > bestN || (n == bestN && id < best) {
				best, bestN = id, n
			}
		}
		targetMetaID = best
	}
	// 单曲 override 改了专辑名 / 专辑艺人，但 body 级参数为空时，metaChanged
	// 此前为 false：不写 meta + 旧 id 清零被删 → 新卡丢封面 / 平台 id / 锁定。
	// 另外 album_id 变了（recompute 产生新组）也必须跟着迁元数据。
	if targetMetaID != albumID {
		metaChanged = true
	}
	metaChanged = metaChanged || overrideAlbumChanged || overrideArtistChanged
	if albumName == "" && overrideAlbumChanged {
		for _, rec := range recs {
			if core.Str(rec["album_id"]) == targetMetaID {
				if v := core.Str(rec["album_name"]); v != "" {
					meta["name"] = v
				}
				break
			}
		}
	}
	if albumArtist == "" && overrideArtistChanged {
		for _, rec := range recs {
			if core.Str(rec["album_id"]) == targetMetaID {
				if v := core.Str(rec["album_artist"]); v != "" {
					meta["artist"] = v
				}
				break
			}
		}
	}
	if metaChanged {
		if len(meta) > 0 {
			if err := albummeta.SaveAlbumMeta(targetMetaID, meta); err != nil {
				WriteErrC(w, 500, "tags_saved_album_meta_failed", "标签已写入，但专辑元数据保存失败："+err.Error(), core.Obj{"detail": err.Error()})
				return
			}
		}
		// 单曲级 override 造成多个新 id 时，主目标之外的组也要有元数据，
		// 否则裂出来的卡全是裸 id。
		seen := map[string]bool{targetMetaID: true, albumID: true}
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
				_ = albummeta.SaveAlbumMeta(aid, extra)
			}
		}
		if targetMetaID != albumID {
			remaining := 0
			for _, t := range jobs.TrackList() {
				if core.Str(t["album_id"]) == albumID {
					remaining++
				}
			}
			if remaining == 0 {
				_ = albummeta.DeleteAlbumMeta(albumID)
			} else if albumMetaHasPlatform(oldMeta) {
				// 主目标已迁到新 id，但旧 id 还剩曲目：平台映射不能两边
				// 都挂（版本对比会按旧专辑拉列表），旧卡只留展示字段。
				if stripped := albumMetaWithoutPlatform(oldMeta); len(stripped) > 0 {
					if err := albummeta.SaveAlbumMeta(albumID, stripped); err != nil {
						Logf("warn", "Failed to clean up the old album platform mapping "+albumID+"："+err.Error())
					}
				}
			}
		}
	}
	WriteJSON(w, 200, core.Obj{"ok": true, "changed": len(recs), "failed": failed, "error_items": failedItems})
}
