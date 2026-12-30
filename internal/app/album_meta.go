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
	"github.com/fanyan1026/MusicLibDoc/internal/store"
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

func newAlbumMetaEditResult(n int) AlbumMetaEditResult {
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
		appendTagFail(&res.Failed, &res.FailedItems, t, out.Fail)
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

// runAlbumMetaEdits 逐首写入专辑/单曲覆盖；alive 为可选的租约/取消检查
// 回调，每首写盘前检查，失效时中止并返回已写入与未处理数量。
func runAlbumMetaEdits(req AlbumMetaEditRequest, alive ...func() bool) AlbumMetaEditResult {
	return applyAlbumMetaEdits(req.AlbumTracks, func(t model.Track) AlbumMetaOneOut {
		return albumMetaOne(t, req)
	}, alive...)
}

// applyAlbumMetaEdits 的正常路径把 pins 交给结果由 handler 释放；panic 时
// 由 defer 回收已收集的 pins，避免封面 GC 因泄漏的 pin 一直跳过缓存。
func applyAlbumMetaEdits(tracks []model.Track, one func(model.Track) AlbumMetaOneOut, alive ...func() bool) (res AlbumMetaEditResult) {
	res = newAlbumMetaEditResult(len(tracks))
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

func albumMetaOne(t model.Track, req AlbumMetaEditRequest) AlbumMetaOneOut {
	ov, hasOv := req.Overrides[t.ID]
	updates, cover, ovAlbum, ovArtist, fail := albumMetaUpdates(t, ov, hasOv, req)
	if fail != nil {
		return AlbumMetaOneOut{Fail: fail}
	}
	if len(updates) == 0 && len(cover) == 0 {
		return AlbumMetaOneOut{Skipped: true}
	}
	path, fail := tagWriteTarget(t)
	if fail != nil {
		return AlbumMetaOneOut{Fail: fail}
	}
	if req.DryRun {
		return AlbumMetaOneOut{Rec: t.Clone(),
			TagsChanged: updates["album"] != "" || updates["album_artist"] != "",
			OvAlbum:     ovAlbum, OvArtist: ovArtist}
	}
	// 先写封面缓存再写音频标签：缓存写失败时音频字节保持原样，避免出现
	// 标签已落盘但结果被计入失败、曲库记录与磁盘不一致的半完成状态。
	rec := t.Clone()
	var pin func()
	if len(cover) > 0 {
		var coverFail *TagEditFail
		rec, pin, coverFail = tagEditWriteCover(rec, path, cover)
		if coverFail != nil {
			return AlbumMetaOneOut{Rec: rec, Pin: pin, Fail: coverFail}
		}
	}
	if fail := tagWriteTags(path, updates, cover); fail != nil {
		if pin != nil {
			pin()
		}
		return AlbumMetaOneOut{Fail: fail}
	}
	rec = applyTagEditFields(rec, updates)
	return AlbumMetaOneOut{
		Rec: rec, Pin: pin,
		TagsChanged: updates["album"] != "" || updates["album_artist"] != "",
		OvAlbum:     ovAlbum, OvArtist: ovArtist,
	}
}

func albumMetaUpdates(t model.Track, ov AlbumTrackOverride, hasOv bool, req AlbumMetaEditRequest) (updates map[string]string, cover []byte, ovAlbum, ovArtist bool, fail *TagEditFail) {
	updates = map[string]string{}
	if req.AlbumName != "" && t.Album != req.AlbumName {
		updates["album"] = req.AlbumName
	}
	if req.AlbumArtist != "" && t.AlbumArtistTag != req.AlbumArtist {
		updates["album_artist"] = req.AlbumArtist
	}
	if !hasOv {
		return updates, nil, false, false, nil
	}
	if v := strings.TrimSpace(ov.Title); v != "" && v != t.Title {
		updates["title"] = v
	}
	if v := strings.TrimSpace(ov.Artist); v != "" && v != t.Artist {
		updates["artist"] = v
	}
	if v := strings.TrimSpace(ov.Album); v != "" && v != t.Album {
		updates["album"] = v
		ovAlbum = true
	}
	if v := strings.TrimSpace(ov.AlbumArtist); v != "" && v != t.AlbumArtistTag {
		updates["album_artist"] = v
		ovArtist = true
	}
	if v := strings.TrimSpace(ov.TrackNo); v != "" && !sameTrackNo(t.TrackNo, v) {
		updates["track"] = v
	}
	cover, fail = decodeCoverRaw(ov.CoverData)
	return updates, cover, ovAlbum, ovArtist, fail
}

// decodeCoverRaw 解码 data URL 或裸 base64 封面并归一化。
func decodeCoverRaw(raw string) ([]byte, *TagEditFail) {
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

func (s *TracksService) SaveAlbumMeta(req AlbumMetaEditRequest, res AlbumMetaEditResult, opts AlbumMetaSaveOptions) error {
	return saveAlbumMetaWithRepo(s.repo(), req, res, opts)
}

func saveAlbumMetaWithRepo(repo library.TrackRepository, req AlbumMetaEditRequest, res AlbumMetaEditResult, opts AlbumMetaSaveOptions) error {
	meta, oldMeta, metaChanged := buildAlbumMeta(req, opts)
	targetMetaID := albumMetaTargetID(res.Recs, req.AlbumID)
	if targetMetaID != req.AlbumID {
		metaChanged = true
	}
	metaChanged = metaChanged || res.OvAlbumChanged || res.OvArtistChanged
	applyOverrideMetaFallback(&meta, req, res, targetMetaID)
	if !metaChanged {
		return nil
	}
	if !meta.IsEmpty() {
		if err := albummeta.SaveAlbumMeta(targetMetaID, meta); err != nil {
			return err
		}
	}
	saveExtraAlbumMetas(res.Recs, targetMetaID, req.AlbumID)
	if targetMetaID != req.AlbumID {
		cleanupOldAlbumMeta(repo, req.AlbumID, oldMeta)
	}
	return nil
}

func buildAlbumMeta(req AlbumMetaEditRequest, opts AlbumMetaSaveOptions) (meta, oldMeta model.Album, changed bool) {
	metas := albummeta.LoadAlbumMeta()
	if m, ok := metas[req.AlbumID]; ok {
		meta = m.Clone()
	}
	oldMeta = meta.Clone()
	changed = req.AlbumName != "" || req.AlbumArtist != ""
	if req.AlbumName != "" {
		meta.Name = req.AlbumName
		meta.Manual = true
		meta.SetExtra("state", "auto")
	}
	if req.AlbumArtist != "" {
		meta.Artist = req.AlbumArtist
		meta.Manual = true
		meta.SetExtra("state", "auto")
	}
	if applyAlbumTagLock(&meta, opts.TagLocked) {
		changed = true
	}
	return meta, oldMeta, changed
}

func applyOverrideMetaFallback(meta *model.Album, req AlbumMetaEditRequest, res AlbumMetaEditResult, targetMetaID string) {
	if req.AlbumName == "" && res.OvAlbumChanged {
		if v := firstFieldForAlbum(res.Recs, targetMetaID, "album_name"); v != "" {
			meta.Name = v
		}
	}
	if req.AlbumArtist == "" && res.OvArtistChanged {
		if v := firstFieldForAlbum(res.Recs, targetMetaID, "album_artist"); v != "" {
			meta.Artist = v
		}
	}
}

func applyAlbumTagLock(meta *model.Album, locked *bool) bool {
	if locked == nil {
		return false
	}
	if *locked {
		meta.TagLocked = true
		return true
	}
	if meta.TagLocked {
		meta.TagLocked = false
		return true
	}
	return false
}

func albumMetaTargetID(recs []model.Track, albumID string) string {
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

func firstFieldForAlbum(recs []model.Track, albumID, field string) string {
	for _, rec := range recs {
		if rec.AlbumID != albumID {
			continue
		}
		var v string
		switch field {
		case "album_name":
			v = rec.AlbumName
		case "album_artist":
			v = rec.AlbumArtist
		default:
			v = ""
		}
		if v != "" {
			return v
		}
	}
	return ""
}

func saveExtraAlbumMetas(recs []model.Track, targetMetaID, oldID string) {
	seen := map[string]bool{targetMetaID: true, oldID: true}
	for _, rec := range recs {
		aid := rec.AlbumID
		if aid == "" || seen[aid] {
			continue
		}
		seen[aid] = true
		extra := model.Album{}
		if v := rec.AlbumName; v != "" {
			extra.Name = v
		}
		if !extra.IsEmpty() {
			if err := albummeta.SaveAlbumMeta(aid, extra); err != nil {
				store.Logf("WARN", "补齐专辑名失败 "+aid+"："+err.Error())
			}
		}
	}
}

func cleanupOldAlbumMeta(repo library.TrackRepository, oldID string, oldMeta model.Album) {
	remaining := 0
	repo.Each(func(t model.Track) {
		if t.AlbumID == oldID {
			remaining++
		}
	})
	if remaining == 0 {
		if err := albummeta.DeleteAlbumMeta(oldID); err != nil {
			store.Logf("WARN", "清理旧专辑元数据失败 "+oldID+"："+err.Error())
		}
		return
	}
	if !albumMetaHasPlatform(oldMeta) {
		return
	}
	if stripped := albumMetaWithoutPlatform(oldMeta); !stripped.IsEmpty() {
		if err := albummeta.SaveAlbumMeta(oldID, stripped); err != nil {
			store.Logf("WARN", "Failed to clean up the old album platform mapping "+oldID+"："+err.Error())
		}
	}
}

func albumMetaHasPlatform(meta model.Album) bool {
	return meta.PlatformID != "" || meta.Source != "" || core.Str(meta.Extra["cover"]) != ""
}

func albumMetaWithoutPlatform(meta model.Album) model.Album {
	return model.Album{Name: meta.Name, Artist: meta.Artist, TagLocked: meta.TagLocked}
}

// DecodeCoverRaw 把请求里的 base64/data-uri 封面解码为字节并限制大小。
func (s *TracksService) DecodeCoverRaw(raw string) ([]byte, *TagEditFail) {
	return decodeCoverRaw(raw)
}

// AlbumMetaUpdates 计算专辑元数据编辑需要写给曲目的字段更新。
func (s *TracksService) AlbumMetaUpdates(t model.Track, ov AlbumTrackOverride, hasOv bool, req AlbumMetaEditRequest) (updates map[string]string, cover []byte, ovAlbum, ovArtist bool, fail *TagEditFail) {
	return albumMetaUpdates(t, ov, hasOv, req)
}

// ApplyOverrideMetaFallback 在目标专辑元数据丢失时按单曲覆盖回退。
func (s *TracksService) ApplyOverrideMetaFallback(meta *model.Album, req AlbumMetaEditRequest, res AlbumMetaEditResult, targetMetaID string) {
	applyOverrideMetaFallback(meta, req, res, targetMetaID)
}

// ApplyAlbumTagLock 应用专辑标签锁定开关并返回是否发生变化。
func (s *TracksService) ApplyAlbumTagLock(meta *model.Album, locked *bool) bool {
	return applyAlbumTagLock(meta, locked)
}

// AlbumMetaTargetID 计算专辑元数据写入的目标 id。
func (s *TracksService) AlbumMetaTargetID(recs []model.Track, albumID string) string {
	return albumMetaTargetID(recs, albumID)
}
