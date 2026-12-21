package app

// 专辑元信息编辑：整张参数 + 单曲级覆盖 → 逐曲标签写入 → 构建/迁移 meta。
// HTTP 只保留请求解析、ACL 和响应。

import (
	"encoding/base64"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

type AlbumMetaEditRequest struct {
	AlbumID     string
	AlbumName   string
	AlbumArtist string
	AlbumTracks []core.Obj
	Overrides   map[string]core.Obj
	DryRun      bool
}

type AlbumMetaEditResult struct {
	Recs            []core.Obj
	Bases           []core.Obj
	Failed          []string
	FailedItems     []core.Obj
	TagsChanged     bool
	OvAlbumChanged  bool
	OvArtistChanged bool
}

type AlbumMetaOneOut struct {
	Rec         core.Obj
	Pin         func()
	Fail        *TagEditFail
	Skipped     bool
	TagsChanged bool
	OvAlbum     bool
	OvArtist    bool
}

func NewAlbumMetaEditResult(n int) AlbumMetaEditResult {
	return AlbumMetaEditResult{
		Recs:        make([]core.Obj, 0, n),
		Bases:       make([]core.Obj, 0, n),
		Failed:      []string{},
		FailedItems: []core.Obj{},
	}
}

func (res *AlbumMetaEditResult) CollectOne(t core.Obj, out AlbumMetaOneOut, pins *TagPins) {
	pins.Add(out.Pin)
	if out.Fail != nil {
		AppendTagFail(&res.Failed, &res.FailedItems, t, out.Fail)
		return
	}
	if out.Skipped {
		return
	}
	res.TagsChanged = res.TagsChanged || out.TagsChanged
	res.OvAlbumChanged = res.OvAlbumChanged || out.OvAlbum
	res.OvArtistChanged = res.OvArtistChanged || out.OvArtist
	res.Recs = append(res.Recs, out.Rec)
	res.Bases = append(res.Bases, t)
}

func ApplyAlbumMetaEdits(req AlbumMetaEditRequest) AlbumMetaEditResult {
	var pins TagPins
	defer pins.Release()
	res := NewAlbumMetaEditResult(len(req.AlbumTracks))
	for _, t := range req.AlbumTracks {
		res.CollectOne(t, AlbumMetaOne(t, req), &pins)
	}
	return res
}

func AlbumMetaOne(t core.Obj, req AlbumMetaEditRequest) AlbumMetaOneOut {
	ov, hasOv := req.Overrides[core.Str(t["id"])]
	updates, cover, ovAlbum, ovArtist, fail := AlbumMetaUpdates(t, ov, hasOv, req)
	if fail != nil {
		return AlbumMetaOneOut{Fail: fail}
	}
	if len(updates) == 0 && len(cover) == 0 {
		return AlbumMetaOneOut{Skipped: true}
	}
	path, fail := TagWriteTarget(t)
	if fail != nil {
		return AlbumMetaOneOut{Fail: fail}
	}
	if req.DryRun {
		return AlbumMetaOneOut{Rec: core.CopyObj(t), TagsChanged: updates["album"] != "" || updates["album_artist"] != "",
			OvAlbum: ovAlbum, OvArtist: ovArtist}
	}
	if fail := TagWriteTags(path, updates, cover); fail != nil {
		return AlbumMetaOneOut{Fail: fail}
	}
	rec := core.CopyObj(t)
	var pin func()
	if len(cover) > 0 {
		var coverFail *TagEditFail
		rec, pin, coverFail = TagEditWriteCover(rec, path, cover)
		if coverFail != nil {
			return AlbumMetaOneOut{Rec: rec, Pin: pin, Fail: coverFail}
		}
	}
	ApplyTagEditFields(rec, updates)
	return AlbumMetaOneOut{
		Rec: rec, Pin: pin,
		TagsChanged: updates["album"] != "" || updates["album_artist"] != "",
		OvAlbum:     ovAlbum, OvArtist: ovArtist,
	}
}

func AlbumMetaUpdates(t core.Obj, ov core.Obj, hasOv bool, req AlbumMetaEditRequest) (updates map[string]string, cover []byte, ovAlbum, ovArtist bool, fail *TagEditFail) {
	updates = map[string]string{}
	if req.AlbumName != "" && core.Str(t["album"]) != req.AlbumName {
		updates["album"] = req.AlbumName
	}
	if req.AlbumArtist != "" && core.Str(t["album_artist_tag"]) != req.AlbumArtist {
		updates["album_artist"] = req.AlbumArtist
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
	if v := strings.TrimSpace(core.Str(ov["track_no"])); v != "" && !SameTrackNo(core.Str(t["track_no"]), v) {
		updates["track"] = v
	}
	cover, fail = DecodeCoverRaw(core.Str(ov["cover_data"]))
	return updates, cover, ovAlbum, ovArtist, fail
}

// DecodeCoverRaw 解码 data URL 或裸 base64 封面并归一化。
func DecodeCoverRaw(raw string) ([]byte, *TagEditFail) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if i := strings.Index(raw, ","); strings.HasPrefix(raw, "data:") && i >= 0 {
		raw = raw[i+1:]
	}
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return nil, &TagEditFail{Code: "cover_invalid_base64", Msg: "封面数据不是有效的 base64"}
	}
	if len(b) == 0 || len(b) > media.CoverEmbedMax {
		return nil, &TagEditFail{Code: "cover_empty", Msg: "封面为空或超过大小上限"}
	}
	norm, _, err := media.NormalizeCoverForEmbedding(b)
	if err != nil {
		return nil, &TagEditFail{Code: "cover_unrecognized", Msg: "封面无法识别 " + err.Error(),
			Params: core.Obj{"detail": err.Error(), "detail_code": "cover_decode_failed"}}
	}
	return norm, nil
}

// SaveAlbumMeta 把提交的人工值/锁定状态落盘，并在 album_id 重算后迁移元数据。
func SaveAlbumMeta(req AlbumMetaEditRequest, res AlbumMetaEditResult, body core.Obj) error {
	return saveAlbumMetaWithRepo(library.Tracks, req, res, body)
}

func (s *Service) SaveAlbumMeta(req AlbumMetaEditRequest, res AlbumMetaEditResult, body core.Obj) error {
	return saveAlbumMetaWithRepo(s.repo(), req, res, body)
}

func saveAlbumMetaWithRepo(repo library.TrackRepository, req AlbumMetaEditRequest, res AlbumMetaEditResult, body core.Obj) error {
	meta, oldMeta, metaChanged := BuildAlbumMeta(req, body)
	targetMetaID := AlbumMetaTargetID(res.Recs, req.AlbumID)
	if targetMetaID != req.AlbumID {
		metaChanged = true
	}
	metaChanged = metaChanged || res.OvAlbumChanged || res.OvArtistChanged
	ApplyOverrideMetaFallback(meta, req, res, targetMetaID)
	if !metaChanged {
		return nil
	}
	if len(meta) > 0 {
		if err := albummeta.SaveAlbumMeta(targetMetaID, meta); err != nil {
			return err
		}
	}
	SaveExtraAlbumMetas(res.Recs, targetMetaID, req.AlbumID)
	if targetMetaID != req.AlbumID {
		cleanupOldAlbumMeta(repo, req.AlbumID, oldMeta)
	}
	return nil
}

func BuildAlbumMeta(req AlbumMetaEditRequest, body core.Obj) (meta, oldMeta core.Obj, changed bool) {
	metas := albummeta.LoadAlbumMeta()
	meta = core.Obj{}
	if m, ok := metas[req.AlbumID].(core.Obj); ok && m != nil {
		meta = core.CopyObj(m)
	}
	oldMeta = core.CopyObj(meta)
	changed = req.AlbumName != "" || req.AlbumArtist != ""
	if req.AlbumName != "" {
		meta["name"] = req.AlbumName
		meta["manual"] = true
		meta["state"] = "auto"
	}
	if req.AlbumArtist != "" {
		meta["artist"] = req.AlbumArtist
		meta["manual"] = true
		meta["state"] = "auto"
	}
	if ApplyAlbumTagLock(meta, body) {
		changed = true
	}
	return meta, oldMeta, changed
}

func ApplyOverrideMetaFallback(meta core.Obj, req AlbumMetaEditRequest, res AlbumMetaEditResult, targetMetaID string) {
	if req.AlbumName == "" && res.OvAlbumChanged {
		if v := FirstFieldForAlbum(res.Recs, targetMetaID, "album_name"); v != "" {
			meta["name"] = v
		}
	}
	if req.AlbumArtist == "" && res.OvArtistChanged {
		if v := FirstFieldForAlbum(res.Recs, targetMetaID, "album_artist"); v != "" {
			meta["artist"] = v
		}
	}
}

func ApplyAlbumTagLock(meta core.Obj, body core.Obj) bool {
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

func AlbumMetaTargetID(recs []core.Obj, albumID string) string {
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

func FirstFieldForAlbum(recs []core.Obj, albumID, field string) string {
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

func SaveExtraAlbumMetas(recs []core.Obj, targetMetaID, oldID string) {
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
				scan.Logf("WARN", "补齐专辑名失败 "+aid+"："+err.Error())
			}
		}
	}
}

func CleanupOldAlbumMeta(oldID string, oldMeta core.Obj) {
	cleanupOldAlbumMeta(library.Tracks, oldID, oldMeta)
}

func cleanupOldAlbumMeta(repo library.TrackRepository, oldID string, oldMeta core.Obj) {
	remaining := 0
	repo.Each(func(t core.Obj) {
		if core.Str(t["album_id"]) == oldID {
			remaining++
		}
	})
	if remaining == 0 {
		if err := albummeta.DeleteAlbumMeta(oldID); err != nil {
			scan.Logf("WARN", "清理旧专辑元数据失败 "+oldID+"："+err.Error())
		}
		return
	}
	if !albumMetaHasPlatform(oldMeta) {
		return
	}
	if stripped := albumMetaWithoutPlatform(oldMeta); len(stripped) > 0 {
		if err := albummeta.SaveAlbumMeta(oldID, stripped); err != nil {
			scan.Logf("WARN", "Failed to clean up the old album platform mapping "+oldID+"："+err.Error())
		}
	}
}

func albumMetaHasPlatform(meta core.Obj) bool {
	return core.Str(meta["id"]) != "" || core.Str(meta["source"]) != "" || core.Str(meta["cover"]) != ""
}

func albumMetaWithoutPlatform(meta core.Obj) core.Obj {
	out := core.Obj{}
	for _, k := range []string{"name", "artist", "tag_locked"} {
		if v, ok := meta[k]; ok {
			out[k] = v
		}
	}
	return out
}
