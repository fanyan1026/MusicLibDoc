package httpapi

// 专辑元数据编辑：整张改专辑名/专辑艺人/封面，叠加单曲级覆盖。
// 写入分两步——先写音频标签与曲库索引，再把 meta 迁到重算后的 album_id。

import (
	"net/http"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

// albumMetaEditReq 是一次专辑编辑的入参（已校验）。
type albumMetaEditReq struct {
	albumID     string
	albumName   string
	albumArtist string
	albumTracks []model.Track
	overrides   map[string]map[string]any
	dryRun      bool
}

type albumMetaEditResponse struct {
	OK         bool                     `json:"ok"`
	Changed    int                      `json:"changed"`
	Failed     []string                 `json:"failed"`
	ErrorItems []app.TagEditFailureItem `json:"error_items"`
	DryRun     bool                     `json:"dry_run"`
}

// albumMetaEditResult 汇总逐曲目写入的结果。
type albumMetaEditResult struct {
	recs            []map[string]any
	bases           []map[string]any
	failed          []string
	failedItems     []app.TagEditFailureItem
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
	req, ok := decodeAlbumMetaEdit(w, body, s.repo())
	if !ok {
		return
	}
	appReq := toAppAlbumMeta(req)
	res := app.ApplyAlbumMetaEdits(appReq)
	// 预检（dry_run）只算出会改哪些曲目与失败原因，不写音频、不写曲库、不迁元数据。
	if !req.dryRun {
		// 专辑名 / 专辑艺人任一变化后按扫描口径整组重算 album_id（组内投票
		// 专辑艺人、整组共享一个 id），保持曲库分组与下一次扫描一致，避免
		// 混名卡 / 按演唱者裂卡。必须放在所有字段更新完之后：只用旧
		// artist_main 算会把新专辑艺人的正确 id 算错。
		// 只改标题/封面时不算：曲库可能因别名配置变化等原因与当前投票口径
		// 存在差异，这时重算只改到 recs、组内其余曲目留在旧 id，反而裂卡。
		if res.TagsChanged {
			recsObj := model.TracksToObj(res.Recs)
			recomputeAlbumIDsForRecs(model.TracksToObj(s.repo().ListTracks()), recsObj)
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
func decodeAlbumMetaEdit(w http.ResponseWriter, body map[string]any, repo library.TrackRepository) (albumMetaEditReq, bool) {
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
	req.overrides = map[string]map[string]any{}
	if raw, ok := body["tracks"].([]interface{}); ok {
		for _, x := range raw {
			m, _ := x.(map[string]interface{})
			if id := core.Str(m["id"]); id != "" {
				req.overrides[id] = map[string]any(m)
			}
		}
	}
	return req, true
}

// toAppAlbumOverride 把 HTTP 单曲覆盖字段转成 app 类型。
func toAppAlbumOverride(ov map[string]any) app.AlbumTrackOverride {
	return app.AlbumTrackOverride{
		Title: core.Str(ov["title"]), Artist: core.Str(ov["artist"]),
		Album: core.Str(ov["album"]), AlbumArtist: core.Str(ov["album_artist"]),
		TrackNo: core.Str(ov["track_no"]), CoverData: core.Str(ov["cover_data"]),
	}
}

func albumMetaSaveOptions(body map[string]any) app.AlbumMetaSaveOptions {
	locked, ok := body["tag_locked"].(bool)
	if !ok {
		return app.AlbumMetaSaveOptions{}
	}
	return app.AlbumMetaSaveOptions{TagLocked: &locked}
}

// toAppAlbumMeta 把 HTTP 解析后的本地请求转成 app 命令参数。
func toAppAlbumMeta(req albumMetaEditReq) app.AlbumMetaEditRequest {
	overrides := make(map[string]app.AlbumTrackOverride, len(req.overrides))
	for id, ov := range req.overrides {
		overrides[id] = toAppAlbumOverride(ov)
	}
	return app.AlbumMetaEditRequest{
		AlbumID: req.albumID, AlbumName: req.albumName, AlbumArtist: req.albumArtist,
		AlbumTracks: req.albumTracks, Overrides: overrides, DryRun: req.dryRun,
	}
}

func toAppAlbumMetaResult(res albumMetaEditResult) app.AlbumMetaEditResult {
	return app.AlbumMetaEditResult{
		Recs: model.TracksFromObj(res.recs), Bases: model.TracksFromObj(res.bases), Failed: res.failed, FailedItems: res.failedItems,
		TagsChanged: res.tagsChanged, OvAlbumChanged: res.ovAlbumChanged, OvArtistChanged: res.ovArtistChanged,
	}
}

func decodeCoverRaw(raw string) ([]byte, *tagEditFail) {
	b, fail := app.DecodeCoverRaw(raw)
	return b, toLocalTagFail(fail)
}

func albumMetaUpdates(t map[string]any, ov map[string]any, hasOv bool, req albumMetaEditReq) (updates map[string]string, cover []byte, ovAlbum, ovArtist bool, fail *tagEditFail) {
	updates, cover, ovAlbum, ovArtist, failApp := app.AlbumMetaUpdates(model.TrackFromObj(t), toAppAlbumOverride(ov), hasOv, toAppAlbumMeta(req))
	return updates, cover, ovAlbum, ovArtist, toLocalTagFail(failApp)
}

var albumMetaTargetID = app.AlbumMetaTargetID

func applyAlbumTagLock(meta map[string]any, body map[string]any) bool {
	locked, ok := body["tag_locked"].(bool)
	if !ok {
		return app.ApplyAlbumTagLock(meta, nil)
	}
	return app.ApplyAlbumTagLock(meta, &locked)
}

func applyOverrideMetaFallback(meta map[string]any, req albumMetaEditReq, res albumMetaEditResult, targetMetaID string) {
	app.ApplyOverrideMetaFallback(meta, toAppAlbumMeta(req), toAppAlbumMetaResult(res), targetMetaID)
}
