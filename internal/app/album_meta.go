// Package app 是业务应用服务层，组合曲库扫描、修复、歌词与整理用例。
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
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

// AlbumTrackOverride 是单曲级元数据覆盖；空字段表示沿用专辑级参数。
type AlbumTrackOverride struct {
	Title       string
	Artist      string
	Album       string
	AlbumArtist string
	TrackNo     string
	CoverData   string
}

type AlbumMetaEditRequest struct {
	AlbumID     string
	AlbumName   string
	AlbumArtist string
	AlbumTracks []model.Track
	Overrides   map[string]AlbumTrackOverride
	DryRun      bool
}

type AlbumMetaEditResult struct {
	Recs            []model.Track
	Bases           []model.Track
	Failed          []string
	FailedItems     []TagEditFailureItem
	TagsChanged     bool
	OvAlbumChanged  bool
	OvArtistChanged bool
	// Canceled 表示租约/写入许可在逐首写盘前失效，循环提前中止。
	Canceled bool
	Skipped  int
	pins     TagPins
}

// ReleasePins 释放编辑期间的封面路径 pin；由 handler 在保存完成后 defer 调用。
func (res *AlbumMetaEditResult) ReleasePins() {
	if res == nil {
		return
	}
	res.pins.Release()
	res.pins = nil
}

type AlbumMetaOneOut struct {
	Rec         model.Track
	Pin         func()
	Fail        *TagEditFail
	Skipped     bool
	TagsChanged bool
	OvAlbum     bool
	OvArtist    bool
}

type AlbumMetaSaveOptions struct {
	TagLocked *bool
}

func NewAlbumMetaEditResult(n int) AlbumMetaEditResult {
	return AlbumMetaEditResult{
		Recs:        make([]model.Track, 0, n),
		Bases:       make([]model.Track, 0, n),
		Failed:      []string{},
		FailedItems: []TagEditFailureItem{},
	}
}

func (res *AlbumMetaEditResult) CollectOne(t model.Track, out AlbumMetaOneOut, pins *TagPins) {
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

// ApplyAlbumMetaEdits 逐首写入专辑/单曲覆盖；alive 为可选的租约/取消检查
// 回调，每首写盘前检查，失效时中止并返回已写入与未处理数量。
func ApplyAlbumMetaEdits(req AlbumMetaEditRequest, alive ...func() bool) AlbumMetaEditResult {
	return applyAlbumMetaEdits(req.AlbumTracks, func(t model.Track) AlbumMetaOneOut {
		return AlbumMetaOne(t, req)
	}, alive...)
}

// applyAlbumMetaEdits 的正常路径把 pins 交给结果由 handler 释放；panic 时
// 由 defer 回收已收集的 pins，避免封面 GC 因泄漏的 pin 一直跳过缓存。
func applyAlbumMetaEdits(tracks []model.Track, one func(model.Track) AlbumMetaOneOut, alive ...func() bool) (res AlbumMetaEditResult) {
	res = NewAlbumMetaEditResult(len(tracks))
	isAlive := func() bool { return len(alive) == 0 || alive[0] == nil || alive[0]() }
	completed := false
	defer func() {
		if !completed {
			res.ReleasePins()
		}
	}()
	for i, t := range tracks {
		if !isAlive() {
			res.Canceled = true
			res.Skipped = len(tracks) - i
			break
		}
		res.CollectOne(t, one(t), &res.pins)
	}
	completed = true
	return res
}

func AlbumMetaOne(t model.Track, req AlbumMetaEditRequest) AlbumMetaOneOut {
	ov, hasOv := req.Overrides[core.Str(t.Obj()["id"])]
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
		return AlbumMetaOneOut{Rec: model.TrackFromObj(core.CopyObj(t.Obj())),
			TagsChanged: updates["album"] != "" || updates["album_artist"] != "",
			OvAlbum:     ovAlbum, OvArtist: ovArtist}
	}
	// 先写封面缓存再写音频标签：缓存写失败时音频字节保持原样，避免出现
	// 标签已落盘但结果被计入失败、曲库记录与磁盘不一致的半完成状态。
	rec := model.TrackFromObj(core.CopyObj(t.Obj()))
	var pin func()
	if len(cover) > 0 {
		var coverFail *TagEditFail
		rec, pin, coverFail = TagEditWriteCover(rec, path, cover)
		if coverFail != nil {
			return AlbumMetaOneOut{Rec: rec, Pin: pin, Fail: coverFail}
		}
	}
	if fail := TagWriteTags(path, updates, cover); fail != nil {
		if pin != nil {
			pin()
		}
		return AlbumMetaOneOut{Fail: fail}
	}
	rec = ApplyTagEditFields(rec, updates)
	return AlbumMetaOneOut{
		Rec: rec, Pin: pin,
		TagsChanged: updates["album"] != "" || updates["album_artist"] != "",
		OvAlbum:     ovAlbum, OvArtist: ovArtist,
	}
}

func AlbumMetaUpdates(t model.Track, ov AlbumTrackOverride, hasOv bool, req AlbumMetaEditRequest) (updates map[string]string, cover []byte, ovAlbum, ovArtist bool, fail *TagEditFail) {
	raw := t.Obj()
	updates = map[string]string{}
	if req.AlbumName != "" && core.Str(raw["album"]) != req.AlbumName {
		updates["album"] = req.AlbumName
	}
	if req.AlbumArtist != "" && core.Str(raw["album_artist_tag"]) != req.AlbumArtist {
		updates["album_artist"] = req.AlbumArtist
	}
	if !hasOv {
		return updates, nil, false, false, nil
	}
	if v := strings.TrimSpace(ov.Title); v != "" && v != core.Str(raw["title"]) {
		updates["title"] = v
	}
	if v := strings.TrimSpace(ov.Artist); v != "" && v != core.Str(raw["artist"]) {
		updates["artist"] = v
	}
	if v := strings.TrimSpace(ov.Album); v != "" && v != core.Str(raw["album"]) {
		updates["album"] = v
		ovAlbum = true
	}
	if v := strings.TrimSpace(ov.AlbumArtist); v != "" && v != core.Str(raw["album_artist_tag"]) {
		updates["album_artist"] = v
		ovArtist = true
	}
	if v := strings.TrimSpace(ov.TrackNo); v != "" && !SameTrackNo(core.Str(raw["track_no"]), v) {
		updates["track"] = v
	}
	cover, fail = DecodeCoverRaw(ov.CoverData)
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
			Params: TagEditFailParams{Detail: err.Error(), DetailCode: "cover_decode_failed"}}
	}
	return norm, nil
}

func (s *Service) SaveAlbumMeta(req AlbumMetaEditRequest, res AlbumMetaEditResult, opts AlbumMetaSaveOptions) error {
	return saveAlbumMetaWithRepo(s.repo(), req, res, opts)
}

func saveAlbumMetaWithRepo(repo library.TrackRepository, req AlbumMetaEditRequest, res AlbumMetaEditResult, opts AlbumMetaSaveOptions) error {
	meta, oldMeta, metaChanged := BuildAlbumMeta(req, opts)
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

func BuildAlbumMeta(req AlbumMetaEditRequest, opts AlbumMetaSaveOptions) (meta, oldMeta model.AlbumMetaFields, changed bool) {
	metas := albummeta.LoadAlbumMeta()
	meta = model.AlbumMetaFields{}
	if m, ok := metas[req.AlbumID].(map[string]any); ok && m != nil {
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
	if ApplyAlbumTagLock(meta, opts.TagLocked) {
		changed = true
	}
	return meta, oldMeta, changed
}

func ApplyOverrideMetaFallback(meta model.AlbumMetaFields, req AlbumMetaEditRequest, res AlbumMetaEditResult, targetMetaID string) {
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

func ApplyAlbumTagLock(meta model.AlbumMetaFields, locked *bool) bool {
	if locked == nil {
		return false
	}
	if *locked {
		meta["tag_locked"] = true
		return true
	}
	if _, had := meta["tag_locked"]; had {
		delete(meta, "tag_locked")
		return true
	}
	return false
}

func AlbumMetaTargetID(recs []model.Track, albumID string) string {
	counts := map[string]int{}
	for _, rec := range recs {
		counts[rec.AlbumID]++
	}
	best, bestN := albumID, -1
	for id, n := range counts {
		if n > bestN || (n == bestN && id < best) {
			best, bestN = id, n
		}
	}
	return best
}

func FirstFieldForAlbum(recs []model.Track, albumID, field string) string {
	for _, rec := range recs {
		if rec.AlbumID != albumID {
			continue
		}
		if v := core.Str(rec.Obj()[field]); v != "" {
			return v
		}
	}
	return ""
}

func SaveExtraAlbumMetas(recs []model.Track, targetMetaID, oldID string) {
	seen := map[string]bool{targetMetaID: true, oldID: true}
	for _, rec := range recs {
		aid := rec.AlbumID
		if aid == "" || seen[aid] {
			continue
		}
		seen[aid] = true
		extra := model.AlbumMetaFields{}
		if v := core.Str(rec.Obj()["album_name"]); v != "" {
			extra["name"] = v
		}
		if len(extra) > 0 {
			if err := albummeta.SaveAlbumMeta(aid, extra); err != nil {
				scan.Logf("WARN", "补齐专辑名失败 "+aid+"："+err.Error())
			}
		}
	}
}

func cleanupOldAlbumMeta(repo library.TrackRepository, oldID string, oldMeta model.AlbumMetaFields) {
	remaining := 0
	repo.Each(func(t model.Track) {
		if t.AlbumID == oldID {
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

func albumMetaHasPlatform(meta model.AlbumMetaFields) bool {
	return core.Str(meta["id"]) != "" || core.Str(meta["source"]) != "" || core.Str(meta["cover"]) != ""
}

func albumMetaWithoutPlatform(meta model.AlbumMetaFields) model.AlbumMetaFields {
	out := model.AlbumMetaFields{}
	for _, k := range []string{"name", "artist", "tag_locked"} {
		if v, ok := meta[k]; ok {
			out[k] = v
		}
	}
	return out
}
