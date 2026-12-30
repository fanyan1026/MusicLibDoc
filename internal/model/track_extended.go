package model

import (
	"fmt"
	"reflect"

	"github.com/fanyan1026/MusicLibDoc/internal/model/presence"
)

// Track 扩展已知字段的出现位定义在 model/presence，这里保留包内别名供状态 setter 使用。
const (
	bitAlbumName         = presence.TrackAlbumName
	bitAlbumDisplay      = presence.TrackAlbumDisplay
	bitAlbumArtistTag    = presence.TrackAlbumArtistTag
	bitAlbumArtistKind   = presence.TrackAlbumArtistKind
	bitAlbumArtistShare  = presence.TrackAlbumArtistShare
	bitIsSingle          = presence.TrackIsSingle
	bitArtistMain        = presence.TrackArtistMain
	bitArtistRaw         = presence.TrackArtistRaw
	bitArtistFeat        = presence.TrackArtistFeat
	bitArtistKind        = presence.TrackArtistKind
	bitDirArtist         = presence.TrackDirArtist
	bitDirAlbum          = presence.TrackDirAlbum
	bitDirAlbumRaw       = presence.TrackDirAlbumRaw
	bitDiscDir           = presence.TrackDiscDir
	bitTagTitle          = presence.TrackTagTitle
	bitTagArtist         = presence.TrackTagArtist
	bitTagAlbum          = presence.TrackTagAlbum
	bitTagTrack          = presence.TrackTagTrack
	bitTagSource         = presence.TrackTagSource
	bitTagWritable       = presence.TrackTagWritable
	bitCoverEmbeddedPath = presence.TrackCoverEmbeddedPath
	bitCoverHash         = presence.TrackCoverHash
	bitCoverEmbedded     = presence.TrackCoverEmbedded
	bitInlineKey         = presence.TrackInlineKey
	bitMtime             = presence.TrackMtime
	bitSize              = presence.TrackSize
	bitSig               = presence.TrackSig
	bitRules             = presence.TrackRules
	bitReused            = presence.TrackReused
	bitLrcTrans          = presence.TrackLrcTrans
	bitLrcFP             = presence.TrackLrcFP
	bitEditedAt          = presence.TrackEditedAt
	bitFlagsAt           = presence.TrackFlagsAt
	bitFixedActions      = presence.TrackFixedActions
	bitAutoSig           = presence.TrackAutoSig
	bitAutoAt            = presence.TrackAutoAt
	bitAutoTry           = presence.TrackAutoTry
	bitAutoTrySig        = presence.TrackAutoTrySig
	bitNotBilingual      = presence.TrackNotBilingual
	bitNotBilingualNote  = presence.TrackNotBilingualNote
	bitPerfectNote       = presence.TrackPerfectNote
	bitInstrumentalBy    = presence.TrackInstrumentalBy
	bitLyricReview       = presence.TrackLyricReview
	bitLyricReviewCode   = presence.TrackLyricReviewCode
	bitLyricReviewParams = presence.TrackLyricReviewParams
	bitCompare           = presence.TrackCompare
	bitLossless          = presence.TrackLossless
	bitLrcWriteError     = presence.TrackLrcWriteError
	bitIssueCount        = presence.TrackIssueCount
	bitPrevID            = presence.TrackPrevID
)

// 导出给 model 包内 codec 使用；外部包通过字段读写，不需要接触这些标记。

// LyricReviewParams 是低覆盖直取提示的结构化参数，JSON 键保持旧协议。
type LyricReviewParams struct {
	Coverage string `json:"coverage"`
	TailGap  string `json:"tail_gap"`
}

// typed-boundary: 未知扩展字段透传边界：Extra 仅保存未识别的历史/插件键
// TrackCompare 是「已有歌词比对」存疑结论。
type TrackCompare struct {
	Verdict string         `json:"verdict,omitempty"`
	Sig     any            `json:"sig,omitempty"`
	Cov     float64        `json:"cov,omitempty"`
	Source  string         `json:"source,omitempty"`
	At      int64          `json:"at,omitempty"`
	Detail  string         `json:"detail,omitempty"`
	Extra   map[string]any `json:"-"`
	present uint16
}

const (
	compareVerdict = presence.CompareVerdict
	compareSig     = presence.CompareSig
	compareCov     = presence.CompareCov
	compareSource  = presence.CompareSource
	compareAt      = presence.CompareAt
	compareDetail  = presence.CompareDetail
)

// Clone 深拷贝比对结论及未知扩展字段。
func (c *TrackCompare) Clone() *TrackCompare {
	if c == nil {
		return nil
	}
	cp := *c
	if c.Sig != nil {
		cp.Sig = CloneValue(c.Sig)
	}
	if c.Extra != nil {
		cp.Extra = CloneValue(c.Extra).(map[string]any)
	}
	return &cp
}

// typed-boundary: 未知扩展字段透传边界：Extra 仅保存未识别的历史/插件键
// TrackLossless 是落库的频谱判定结论（原 lossless 对象）。
type TrackLossless struct {
	Level      string         `json:"level,omitempty"`
	CutoffHz   float64        `json:"cutoff_hz,omitempty"`
	NyquistHz  float64        `json:"nyquist_hz,omitempty"`
	CliffDB    float64        `json:"cliff_db,omitempty"`
	HFDB       float64        `json:"hf_db,omitempty"`
	EffBits    int            `json:"eff_bits,omitempty"`
	Channel    string         `json:"channel,omitempty"`
	Channels   int            `json:"channels,omitempty"`
	Bits       int            `json:"bits,omitempty"`
	Reasons    []string       `json:"reasons,omitempty"`
	Sig        string         `json:"sig,omitempty"`
	At         int64          `json:"at,omitempty"`
	AnalyzedAt string         `json:"analyzed_at,omitempty"`
	Extra      map[string]any `json:"-"`
	present    uint16
}

const (
	losslessLevel      = presence.LosslessLevel
	losslessCutoff     = presence.LosslessCutoff
	losslessNyquist    = presence.LosslessNyquist
	losslessCliff      = presence.LosslessCliff
	losslessHF         = presence.LosslessHF
	losslessEffBits    = presence.LosslessEffBits
	losslessChannel    = presence.LosslessChannel
	losslessChannels   = presence.LosslessChannels
	losslessBits       = presence.LosslessBits
	losslessReasons    = presence.LosslessReasons
	losslessSig        = presence.LosslessSig
	losslessAt         = presence.LosslessAt
	losslessAnalyzedAt = presence.LosslessAnalyzedAt
	losslessAll        = presence.LosslessAll
)

// MarkComplete 标记所有标准字段都参与输出；直接构造的判定结论沿用旧 toObj 的完整字段集。
func (v *TrackLossless) MarkComplete() {
	if v != nil {
		v.present = losslessAll
	}
}

// Clone 深拷贝无损结论及未知扩展字段。
func (v *TrackLossless) Clone() *TrackLossless {
	if v == nil {
		return nil
	}
	cp := *v
	if v.Reasons != nil {
		cp.Reasons = append([]string(nil), v.Reasons...)
	}
	if v.Extra != nil {
		cp.Extra = CloneValue(v.Extra).(map[string]any)
	}
	return &cp
}

// HasReason 判断结论是否带指定线索码。
func (v *TrackLossless) HasReason(code string) bool {
	if v == nil {
		return false
	}
	for _, r := range v.Reasons {
		if r == code {
			return true
		}
	}
	return false
}

// IssueDetail 由存量结论重建问题描述，供扫描后复原 issue 使用。
func (v *TrackLossless) IssueDetail() string {
	if v != nil && v.CutoffHz > 0 {
		return fmt.Sprintf("疑似有损转码（内容止于 %.1fkHz）", v.CutoffHz/1000)
	}
	return "疑似有损转码（容器内编码为有损格式）"
}

// ClearCoverEmbedded 只清掉历史内嵌封面原始数据，保留封面缓存路径。
func (t *Track) ClearCoverEmbedded() {
	t.CoverEmbedded = nil
	t.present &^= bitCoverEmbedded
}

// SetCoverRef 写入封面缓存路径与内容哈希。
func (t *Track) SetCoverRef(path, hash string) {
	t.CoverEmbeddedPath = path
	t.CoverHash = hash
	t.present |= bitCoverEmbeddedPath | bitCoverHash
}

// ClearCoverRef 清空封面缓存定位字段（含历史内嵌封面原始数据）。
func (t *Track) ClearCoverRef() {
	t.CoverEmbeddedPath, t.CoverHash, t.CoverEmbedded = "", "", nil
	t.present &^= bitCoverEmbeddedPath | bitCoverHash | bitCoverEmbedded
}

// ClearLyricReview 清除歌词待确认提示。
func (t *Track) ClearLyricReview() {
	t.LyricReview, t.LyricReviewCode, t.LyricReviewParams = "", "", nil
	t.present &^= bitLyricReview | bitLyricReviewCode | bitLyricReviewParams
}

// CopyLyricReviewFrom 用另一条曲目的完整歌词待确认提示（含出现标记）覆盖当前记录，
// 返回是否发生变化。
func (t *Track) CopyLyricReviewFrom(src Track) bool {
	const mask = bitLyricReview | bitLyricReviewCode | bitLyricReviewParams
	changed := t.LyricReview != src.LyricReview || t.LyricReviewCode != src.LyricReviewCode ||
		!reflect.DeepEqual(t.LyricReviewParams, src.LyricReviewParams) ||
		(t.present&mask) != (src.present&mask)
	t.LyricReview = src.LyricReview
	t.LyricReviewCode = src.LyricReviewCode
	if src.LyricReviewParams != nil {
		p := *src.LyricReviewParams
		t.LyricReviewParams = &p
	} else {
		t.LyricReviewParams = nil
	}
	t.present = (t.present &^ mask) | (src.present & mask)
	return changed
}

// ClearPrevID 清除重命名来源记录 ID。
func (t *Track) ClearPrevID() {
	t.PrevID = ""
	t.present &^= bitPrevID
}

// ClearLrcTrans 清除歌词翻译标记。
func (t *Track) ClearLrcTrans() {
	t.LrcTrans = false
	t.present &^= bitLrcTrans
}

// ClearReused 清除扫描复用标记，避免写入曲库。
func (t *Track) ClearReused() {
	t.Reused = false
	t.present &^= bitReused
}

// ClearNotes 清除失效说明备注。
func (t *Track) ClearPerfectNote() {
	t.PerfectNote = ""
	t.present &^= bitPerfectNote
}

// ClearNotBilingualNote 清除非双语失效说明。
func (t *Track) ClearNotBilingualNote() {
	t.NotBilingualNote = ""
	t.present &^= bitNotBilingualNote
}

// SetLrcTrans 写入/更新歌词翻译标记。
func (t *Track) SetLrcTrans(v bool) {
	t.LrcTrans = v
	t.present |= bitLrcTrans
}

// HasLrcTrans 判断记录是否带歌词翻译来源标记（值可以是 false）。
func (t Track) HasLrcTrans() bool {
	return t.LrcTrans || t.present&bitLrcTrans != 0
}

// HasSig 判断记录是否保存过扫描签名。
func (t Track) HasSig() bool {
	return t.Sig != nil || t.present&bitSig != 0
}

// HasCoverEmbedded 判断记录是否带内嵌封面原始数据。
func (t Track) HasCoverEmbedded() bool {
	return t.CoverEmbedded != nil || t.present&bitCoverEmbedded != 0
}

// HasLossless 判断记录是否保存过无损判定结论。
func (t Track) HasLossless() bool {
	return t.Lossless != nil || t.present&bitLossless != 0
}

// HasRules 判断记录是否保存过检查规则版本。
func (t Track) HasRules() bool {
	return t.Rules != "" || t.present&bitRules != 0
}

// SetAlbumArtistKind 写入专辑艺人归类（即使为空也保持历史字段形状）。
func (t *Track) SetAlbumArtistKind(v string) {
	t.AlbumArtistKind = v
	t.present |= bitAlbumArtistKind
}

// SetAlbumArtistShare 写入专辑艺人占比。
func (t *Track) SetAlbumArtistShare(v float64) {
	t.AlbumArtistShare = v
	t.present |= bitAlbumArtistShare
}

// SetIsSingle 写入单曲归类。
func (t *Track) SetIsSingle(v bool) {
	t.IsSingle = v
	t.present |= bitIsSingle
}

// SetTagTitle 写入音频 TITLE 标签原值（空值也记录已探测）。
func (t *Track) SetTagTitle(v string) {
	t.TagTitle = v
	t.present |= bitTagTitle
}

// SetTagArtist 写入音频 ARTIST 标签原值（空值也记录已探测）。
func (t *Track) SetTagArtist(v string) {
	t.TagArtist = v
	t.present |= bitTagArtist
}

// SetTagAlbum 写入音频 ALBUM 标签原值。
func (t *Track) SetTagAlbum(v string) {
	t.TagAlbum = v
	t.present |= bitTagAlbum
}

// SetTagTrack 写入音频 TRACKNUMBER 标签原值。
func (t *Track) SetTagTrack(v string) {
	t.TagTrack = v
	t.present |= bitTagTrack
}

// SetTagSource 写入标签探测来源。
func (t *Track) SetTagSource(v string) {
	t.TagSource = v
	t.present |= bitTagSource
}

// SetTagWritable 写入标签是否可写。
func (t *Track) SetTagWritable(v bool) {
	t.TagWritable = v
	t.present |= bitTagWritable
}

// HasTagTitle 判断记录是否保存过 TAG_TITLE 探测值（可为空）。
func (t Track) HasTagTitle() bool { return t.TagTitle != "" || t.present&bitTagTitle != 0 }

// HasTagArtist 判断记录是否保存过 TAG_ARTIST 探测值（可为空）。
func (t Track) HasTagArtist() bool { return t.TagArtist != "" || t.present&bitTagArtist != 0 }

// HasTagTrack 判断记录是否保存过 TAG_TRACK 探测值（可为空）。
func (t Track) HasTagTrack() bool { return t.TagTrack != "" || t.present&bitTagTrack != 0 }

// HasTagAlbum 判断记录是否保存过 TAG_ALBUM 探测值（可为空）。
func (t Track) HasTagAlbum() bool { return t.TagAlbum != "" || t.present&bitTagAlbum != 0 }

// PresenceBits 返回解码时记录的扩展已知字段出现标记。
func (t Track) PresenceBits() uint64 { return t.present }

// SetPresenceBits 设置扩展已知字段出现标记，供库保存三方合并同步字段形状。
func (t *Track) SetPresenceBits(v uint64) { t.present = v }

// HasReused 判断记录是否带扫描复用标记（值可为 false）。
func (t Track) HasReused() bool { return t.Reused || t.present&bitReused != 0 }

// HasFlagsAt 判断记录是否保存过人工标记更新时间。
func (t Track) HasFlagsAt() bool { return t.FlagsAt != 0 || t.present&bitFlagsAt != 0 }

// SetFlagsAt 写入人工标记更新时间（零值也保持字段存在）。
func (t *Track) SetFlagsAt(v int64) { t.FlagsAt = v; t.present |= bitFlagsAt }

// ClearFlagsAt 清除人工标记更新时间。
func (t *Track) ClearFlagsAt() { t.FlagsAt = 0; t.present &^= bitFlagsAt }

// HasEditedAt 判断记录是否保存过内容编辑时间。
func (t Track) HasEditedAt() bool { return t.EditedAt != 0 || t.present&bitEditedAt != 0 }

// SetEditedAt 写入内容编辑时间（零值也保持字段存在）。
func (t *Track) SetEditedAt(v int64) { t.EditedAt = v; t.present |= bitEditedAt }

// ClearEditedAt 清除内容编辑时间。
func (t *Track) ClearEditedAt() { t.EditedAt = 0; t.present &^= bitEditedAt }

// HasAutoSig 判断记录是否保存过自动刮削基线。
func (t Track) HasAutoSig() bool { return t.AutoSig != "" || t.present&bitAutoSig != 0 }

// SetAutoSig 写入自动刮削基线。
func (t *Track) SetAutoSig(v string) { t.AutoSig = v; t.present |= bitAutoSig }

// ClearAutoSig 清除自动刮削基线。
func (t *Track) ClearAutoSig() { t.AutoSig = ""; t.present &^= bitAutoSig }

// HasAutoAt 判断记录是否保存过自动刮削时间。
func (t Track) HasAutoAt() bool { return t.AutoAt != 0 || t.present&bitAutoAt != 0 }

// SetAutoAt 写入自动刮削时间。
func (t *Track) SetAutoAt(v int64) { t.AutoAt = v; t.present |= bitAutoAt }

// ClearAutoAt 清除自动刮削时间。
func (t *Track) ClearAutoAt() { t.AutoAt = 0; t.present &^= bitAutoAt }

// HasAutoTry 判断记录是否保存过自动刮削重试次数。
func (t Track) HasAutoTry() bool { return t.AutoTry != 0 || t.present&bitAutoTry != 0 }

// SetAutoTry 写入自动刮削重试次数。
func (t *Track) SetAutoTry(v int) { t.AutoTry = v; t.present |= bitAutoTry }

// ClearAutoTry 清除自动刮削重试次数。
func (t *Track) ClearAutoTry() { t.AutoTry = 0; t.present &^= bitAutoTry }

// HasAutoTrySig 判断记录是否保存过自动刮削重试基线。
func (t Track) HasAutoTrySig() bool { return t.AutoTrySig != "" || t.present&bitAutoTrySig != 0 }

// SetAutoTrySig 写入自动刮削重试基线。
func (t *Track) SetAutoTrySig(v string) { t.AutoTrySig = v; t.present |= bitAutoTrySig }

// ClearAutoTrySig 清除自动刮削重试基线。
func (t *Track) ClearAutoTrySig() { t.AutoTrySig = ""; t.present &^= bitAutoTrySig }

// HasFixedActions 判断记录是否保存过已执行修复动作列表。
func (t Track) HasFixedActions() bool { return t.FixedActions != nil || t.present&bitFixedActions != 0 }

// SetFixedActions 写入已执行修复动作列表。
func (t *Track) SetFixedActions(v []any) { t.FixedActions = v; t.present |= bitFixedActions }

// ClearFixedActions 清除已执行修复动作列表。
func (t *Track) ClearFixedActions() { t.FixedActions = nil; t.present &^= bitFixedActions }

// HasPrevID 判断记录是否保存过重命名来源 ID。
func (t Track) HasPrevID() bool { return t.PrevID != "" || t.present&bitPrevID != 0 }

// SetPrevID 写入重命名来源 ID。
func (t *Track) SetPrevID(v string) { t.PrevID = v; t.present |= bitPrevID }

// HasLyricReview 判断记录是否带歌词待确认提示（值可为空）。
func (t Track) HasLyricReview() bool {
	return t.LyricReview != "" || t.LyricReviewCode != "" || t.LyricReviewParams != nil ||
		t.present&(bitLyricReview|bitLyricReviewCode|bitLyricReviewParams) != 0
}

// SetLyricReview 整体写入歌词待确认提示。
func (t *Track) SetLyricReview(text, code string, params *LyricReviewParams) {
	t.LyricReview = text
	t.LyricReviewCode = code
	t.LyricReviewParams = nil
	if params != nil {
		p := *params
		t.LyricReviewParams = &p
	}
	t.present |= bitLyricReview | bitLyricReviewCode | bitLyricReviewParams
}

// SetAutoBaselines 写入自动刮削基线与重试状态。
func (t *Track) SetAutoBaselines(sig string, at int64, try int, trySig string) {
	t.SetAutoSig(sig)
	t.SetAutoAt(at)
	t.SetAutoTry(try)
	t.SetAutoTrySig(trySig)
}
