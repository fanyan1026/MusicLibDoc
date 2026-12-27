package httpapi

// 专辑元数据编辑：整张改专辑名/专辑艺人/封面，叠加单曲级覆盖。
// 写入分两步——先写音频标签与曲库索引，再把 meta 迁到重算后的 album_id。

import (
	"net/http"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobs"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// albumMetaEditReq 是一次专辑编辑的入参（已校验）。
type albumMetaEditReq struct {
	albumID     string
	albumName   string
	albumArtist string
	albumTracks []model.Track
	overrides   map[string]app.AlbumTrackOverride
	dryRun      bool
}

type albumMetaEditResponse struct {
	OK         bool                     `json:"ok"`
	Changed    int                      `json:"changed"`
	Failed     []string                 `json:"failed"`
	ErrorItems []app.TagEditFailureItem `json:"error_items"`
	DryRun     bool                     `json:"dry_run"`
	// Partial 表示音频标签已写盘，但租约失效导致曲库索引未保存。
	Partial bool   `json:"partial,omitempty"`
	Aborted string `json:"aborted,omitempty"`
	Skipped int    `json:"skipped,omitempty"`
}

// writeAlbumMetaPartial 在标签已写盘但租约失效、索引未保存时返回显式部分完成。
func writeAlbumMetaPartial(w http.ResponseWriter, res app.AlbumMetaEditResult) {
	WriteJSON(w, 200, albumMetaEditResponse{
		OK: false, Partial: true, Aborted: "manual_write_lease_expired",
		Changed: len(res.Recs), Failed: res.Failed, ErrorItems: res.FailedItems, Skipped: res.Skipped,
	})
}

func (s *Server) handleAlbumMetaEdit(w http.ResponseWriter, r *http.Request) {
	// 可能携带封面 data URL（12MB 原图 base64 后约 16MB），放宽请求体限额。
	body, ok := ReadBodyOrRejectLimit(w, r, MaxCoverBodyBytes)
	if !ok {
		return
	}
	if !requireBoolFields(w, body, "dry_run", "tag_locked", "has_cover") {
		return
	}
	req, ok := decodeAlbumMetaEdit(w, body, s.repo())
	if !ok {
		return
	}
	var token uint64
	if !req.dryRun {
		token, ok = s.beginManualWrite(w, r)
		if !ok {
			return
		}
		defer jobs.ReleaseScanSlot("manual-write", token)
	}
	appReq := toAppAlbumMeta(req)
	if !req.dryRun && !manualWriteLeaseOK(w, token) {
		return
	}
	res := app.ApplyAlbumMetaEdits(appReq, manualWriteAlive(req.dryRun, token))
	defer res.ReleasePins()
	// 预检（dry_run）只算出会改哪些曲目与失败原因，不写音频、不写曲库、不迁元数据。
	if !req.dryRun {
		if res.Canceled || !jobs.ScanSlotLeaseValid("manual-write", token) {
			writeAlbumMetaPartial(w, res)
			return
		}
		// 专辑名 / 专辑艺人任一变化后按扫描口径整组重算 album_id（组内投票
		// 专辑艺人、整组共享一个 id），保持曲库分组与下一次扫描一致，避免
		// 混名卡 / 按演唱者裂卡。必须放在所有字段更新完之后：只用旧
		// artist_main 算会把新专辑艺人的正确 id 算错。
		// 只改标题/封面时不算：曲库可能因别名配置变化等原因与当前投票口径
		// 存在差异，这时重算只改到 recs、组内其余曲目留在旧 id，反而裂卡。
		if res.TagsChanged {
			recsObj := model.TracksToObj(res.Recs)
			recomputeAlbumIDsForRecs(collectTracksForRecompute(s.repo(), recsObj), recsObj)
			// 重算会就地改写 rec 的 album_id/artist_id，同步回 typed 结果，
			// 后续 SaveAlbumMeta 才能按新 album_id 落元数据并清理旧卡。
			res.Recs = model.TracksFromObj(recsObj)
		}
		if err := s.repo().SaveTracks(res.Recs, res.Bases); err != nil {
			WriteErrC(w, 500, "tags_saved_index_failed", "标签已写入，但曲库索引保存失败："+err.Error(), model.NoteParams{"detail": err.Error()})
			return
		}
		if err := s.App.SaveAlbumMeta(appReq, res, albumMetaSaveOptions(body)); err != nil {
			WriteErrC(w, 500, "tags_saved_album_meta_failed", "标签已写入，但专辑元数据保存失败："+err.Error(), model.NoteParams{"detail": err.Error()})
			return
		}
	}
	WriteJSON(w, 200, albumMetaEditResponse{OK: len(res.Failed) == 0, Changed: len(res.Recs), Failed: res.Failed,
		ErrorItems: res.FailedItems, DryRun: req.dryRun})
}

// decodeAlbumMetaEdit 校验 album_id、长度上限，收集专辑曲目与单曲级覆盖。
func decodeAlbumMetaEdit(w http.ResponseWriter, body RequestBody, repo library.TrackRepository) (albumMetaEditReq, bool) {
	req := albumMetaEditReq{albumID: core.Str(body["album_id"])}
	if req.albumID == "" {
		WriteErrC(w, 400, "missing_album_id", "缺少 album_id", nil)
		return req, false
	}
	req.albumName = strings.TrimSpace(core.Str(body["album_name"]))
	req.albumArtist = strings.TrimSpace(core.Str(body["album_artist"]))
	// dry_run 的类型已在 handler 入口由 requireBoolFields 严格校验，这里只取布尔值。
	req.dryRun, _ = body["dry_run"].(bool)
	if len(req.albumName) > 200 || len(req.albumArtist) > 200 {
		WriteErrC(w, 400, "album_meta_too_long", "专辑名/专辑艺人过长", nil)
		return req, false
	}
	repo.Each(func(t model.Track) {
		if t.AlbumID == req.albumID {
			req.albumTracks = append(req.albumTracks, t)
		}
	})
	if len(req.albumTracks) == 0 {
		WriteErrC(w, 404, "album_not_found_or_empty", "专辑不存在或没有曲目", nil)
		return req, false
	}
	// 单曲级覆盖：只改用户明确提交的曲目，未提交的曲目保持原样。
	req.overrides = map[string]app.AlbumTrackOverride{}
	if raw, ok := body["tracks"].([]interface{}); ok {
		for _, x := range raw {
			m, _ := x.(map[string]interface{})
			if id := core.Str(m["id"]); id != "" {
				req.overrides[id] = app.AlbumTrackOverride{
					Title: core.Str(m["title"]), Artist: core.Str(m["artist"]),
					Album: core.Str(m["album"]), AlbumArtist: core.Str(m["album_artist"]),
					TrackNo: core.Str(m["track_no"]), CoverData: core.Str(m["cover_data"]),
				}
			}
		}
	}
	return req, true
}

func albumMetaSaveOptions(body RequestBody) app.AlbumMetaSaveOptions {
	locked, ok := body["tag_locked"].(bool)
	if !ok {
		return app.AlbumMetaSaveOptions{}
	}
	return app.AlbumMetaSaveOptions{TagLocked: &locked}
}

// toAppAlbumMeta 把 HTTP 解析后的本地请求转成 app 命令参数。
func toAppAlbumMeta(req albumMetaEditReq) app.AlbumMetaEditRequest {
	return app.AlbumMetaEditRequest{
		AlbumID: req.albumID, AlbumName: req.albumName, AlbumArtist: req.albumArtist,
		AlbumTracks: req.albumTracks, Overrides: req.overrides, DryRun: req.dryRun,
	}
}

func decodeCoverRaw(raw string) ([]byte, *tagEditFail) {
	b, fail := app.DecodeCoverRaw(raw)
	return b, toLocalTagFail(fail)
}

func albumMetaUpdates(track model.Track, ov app.AlbumTrackOverride, hasOv bool, req albumMetaEditReq) (updates map[string]string, cover []byte, ovAlbum, ovArtist bool, fail *tagEditFail) {
	updates, cover, ovAlbum, ovArtist, failApp := app.AlbumMetaUpdates(track, ov, hasOv, toAppAlbumMeta(req))
	return updates, cover, ovAlbum, ovArtist, toLocalTagFail(failApp)
}

var albumMetaTargetID = app.AlbumMetaTargetID

func applyAlbumTagLock(meta map[string]any, body RequestBody) bool {
	locked, ok := body["tag_locked"].(bool)
	if !ok {
		return app.ApplyAlbumTagLock(meta, nil)
	}
	return app.ApplyAlbumTagLock(meta, &locked)
}

func applyOverrideMetaFallback(meta map[string]any, req albumMetaEditReq, res app.AlbumMetaEditResult, targetMetaID string) {
	app.ApplyOverrideMetaFallback(meta, toAppAlbumMeta(req), res, targetMetaID)
}
