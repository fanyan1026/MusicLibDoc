package httpapi

// 专辑元数据编辑：整张改专辑名/专辑艺人/封面，叠加单曲级覆盖。
// 写入分两步——先写音频标签与曲库索引，再把 meta 迁到重算后的 album_id。

import (
	"net/http"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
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

// albumMetaPartialResponse 在标签已写盘但租约失效、索引未保存时返回显式部分完成。
func albumMetaPartialResponse(res app.AlbumMetaEditResult) httpkit.Response {
	return httpkit.Response{Body: albumMetaEditResponse{
		OK: false, Partial: true, Aborted: "manual_write_lease_expired",
		Changed: len(res.Recs), Failed: res.Failed, ErrorItems: res.FailedItems, Skipped: res.Skipped,
	}}
}

func (s *Server) albumMetaEdit(r *http.Request) (httpkit.Response, error) {
	// 可能携带封面 data URL（12MB 原图 base64 后约 16MB），放宽请求体限额。
	body, err := readBodyLimit(r, MaxCoverBodyBytes)
	if err != nil {
		return httpkit.Response{}, err
	}
	if err := boolFieldsError(body, "dry_run", "tag_locked", "has_cover"); err != nil {
		return httpkit.Response{}, err
	}
	req, err := decodeAlbumMetaEdit(body, s.repo())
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
	appReq := toAppAlbumMeta(req)
	if !req.dryRun {
		if err := manualWriteLeaseError(token); err != nil {
			return httpkit.Response{}, err
		}
	}
	res := app.ApplyAlbumMetaEdits(appReq, manualWriteAlive(req.dryRun, token))
	defer res.ReleasePins()
	if !req.dryRun {
		if res.Canceled || !jobs.ScanSlotLeaseValid("manual-write", token) {
			return albumMetaPartialResponse(res), nil
		}
		if fail := s.App.SaveAlbumMetaEdit(appReq, res, albumMetaSaveOptions(body)); fail != nil {
			params := model.NoteParams{}
			if fail.Params.Detail != "" {
				params["detail"] = fail.Params.Detail
			}
			return httpkit.Response{}, httpkit.NewHandlerError(fail.Status, fail.Code, fail.Msg, params)
		}
	}
	return httpkit.Response{Body: albumMetaEditResponse{OK: len(res.Failed) == 0, Changed: len(res.Recs), Failed: res.Failed,
		ErrorItems: res.FailedItems, DryRun: req.dryRun}}, nil
}

// decodeAlbumMetaEdit 校验 album_id、长度上限，收集专辑曲目与单曲级覆盖。
func decodeAlbumMetaEdit(body RequestBody, repo library.TrackRepository) (albumMetaEditReq, error) {
	req := albumMetaEditReq{albumID: core.Str(body["album_id"])}
	if req.albumID == "" {
		return req, httpkit.NewHandlerError(400, "missing_album_id", "缺少 album_id", nil)
	}
	req.albumName = strings.TrimSpace(core.Str(body["album_name"]))
	req.albumArtist = strings.TrimSpace(core.Str(body["album_artist"]))
	// dry_run 的类型已在 handler 入口由 boolFieldsError 严格校验，这里只取布尔值。
	req.dryRun, _ = body["dry_run"].(bool)
	if len(req.albumName) > 200 || len(req.albumArtist) > 200 {
		return req, httpkit.NewHandlerError(400, "album_meta_too_long", "专辑名/专辑艺人过长", nil)
	}
	repo.Each(func(t model.Track) {
		if t.AlbumID == req.albumID {
			req.albumTracks = append(req.albumTracks, t)
		}
	})
	if len(req.albumTracks) == 0 {
		return req, httpkit.NewHandlerError(404, "album_not_found_or_empty", "专辑不存在或没有曲目", nil)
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
	return req, nil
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

func applyAlbumTagLock(meta *model.Album, body RequestBody) bool {
	locked, ok := body["tag_locked"].(bool)
	if !ok {
		return app.ApplyAlbumTagLock(meta, nil)
	}
	return app.ApplyAlbumTagLock(meta, &locked)
}

func applyOverrideMetaFallback(meta *model.Album, req albumMetaEditReq, res app.AlbumMetaEditResult, targetMetaID string) {
	app.ApplyOverrideMetaFallback(meta, toAppAlbumMeta(req), res, targetMetaID)
}
