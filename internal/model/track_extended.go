package model

import (
	"fmt"
	"reflect"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// Track 扩展已知字段在解码时的出现标记。标记只记录“旧 map 里出现过这个键”，
// 用于让历史上的空字符串/false/0 在 Obj 往返时保持原形状；领域代码可以直接读写字段。
const (
	bitAlbumName uint64 = 1 << iota
	bitAlbumDisplay
	bitAlbumArtistTag
	bitAlbumArtistKind
	bitAlbumArtistShare
	bitIsSingle
	bitArtistMain
	bitArtistRaw
	bitArtistFeat
	bitArtistKind
	bitDirArtist
	bitDirAlbum
	bitDirAlbumRaw
	bitDiscDir
	bitTagTitle
	bitTagArtist
	bitTagAlbum
	bitTagTrack
	bitTagSource
	bitTagWritable
	bitCoverEmbeddedPath
	bitCoverHash
	bitCoverEmbedded
	bitInlineKey
	bitMtime
	bitSize
	bitSig
	bitRules
	bitReused
	bitLrcTrans
	bitLrcFP
	bitEditedAt
	bitFlagsAt
	bitFixedActions
	bitAutoSig
	bitAutoAt
	bitAutoTry
	bitAutoTrySig
	bitNotBilingual
	bitNotBilingualNote
	bitPerfectNote
	bitInstrumentalBy
	bitLyricReview
	bitLyricReviewCode
	bitLyricReviewParams
	bitCompare
	bitLossless
	bitLrcWriteError
	bitIssueCount
	bitPrevID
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
	compareVerdict uint16 = 1 << iota
	compareSig
	compareCov
	compareSource
	compareAt
	compareDetail
)

func compareFromObj(o map[string]any) *TrackCompare {
	if o == nil {
		return nil
	}
	c := &TrackCompare{Extra: map[string]any{}}
	for k, v := range o {
		switch k {
		case "verdict":
			c.Verdict, c.present = core.Str(v), c.present|compareVerdict
		case "sig":
			c.Sig, c.present = v, c.present|compareSig
		case "cov":
			c.Cov, c.present = core.NumOr(v, 0), c.present|compareCov
		case "source":
			c.Source, c.present = core.Str(v), c.present|compareSource
		case "at":
			c.At, c.present = int64(core.NumOr(v, 0)), c.present|compareAt
		case "detail":
			c.Detail, c.present = core.Str(v), c.present|compareDetail
		default:
			c.Extra[k] = v
		}
	}
	return c
}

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

func (c *TrackCompare) obj(deep bool) map[string]any {
	if c == nil {
		return nil
	}
	var o map[string]any
	if deep && c.Extra != nil {
		o = core.CopyObj(c.Extra)
	} else {
		o = make(map[string]any, len(c.Extra)+6)
		for k, v := range c.Extra {
			o[k] = v
		}
	}
	putStr := func(k, v string, bit uint16) {
		if v != "" || c.present&bit != 0 {
			o[k] = v
		}
	}
	putStr("verdict", c.Verdict, compareVerdict)
	putStr("source", c.Source, compareSource)
	putStr("detail", c.Detail, compareDetail)
	if c.Sig != nil || c.present&compareSig != 0 {
		o["sig"] = c.Sig
	}
	if c.Cov != 0 || c.present&compareCov != 0 {
		o["cov"] = c.Cov
	}
	if c.At != 0 || c.present&compareAt != 0 {
		o["at"] = c.At
	}
	return o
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
	losslessLevel uint16 = 1 << iota
	losslessCutoff
	losslessNyquist
	losslessCliff
	losslessHF
	losslessEffBits
	losslessChannel
	losslessChannels
	losslessBits
	losslessReasons
	losslessSig
	losslessAt
	losslessAnalyzedAt
	losslessAll = losslessLevel | losslessCutoff | losslessNyquist | losslessCliff | losslessHF |
		losslessEffBits | losslessChannel | losslessChannels | losslessBits | losslessReasons |
		losslessSig | losslessAt | losslessAnalyzedAt
)

func stringsFromAny(v any) []string {
	switch x := v.(type) {
	case []string:
		return append([]string(nil), x...)
	case []any:
		out := make([]string, 0, len(x))
		for _, it := range x {
			if s, ok := it.(string); ok {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

// LosslessFromAny 把旧 map / NoteParams 形态的 lossless 解析为结构体。
func LosslessFromAny(raw any) (*TrackLossless, bool) {
	var m map[string]any
	switch x := raw.(type) {
	case map[string]any:
		m = x
	case NoteParams:
		m = x
	default:
		return nil, false
	}
	if m == nil {
		return nil, false
	}
	v := &TrackLossless{Extra: map[string]any{}}
	for k, val := range m {
		switch k {
		case "level":
			v.Level, v.present = core.Str(val), v.present|losslessLevel
		case "cutoff_hz":
			v.CutoffHz, v.present = core.NumOr(val, 0), v.present|losslessCutoff
		case "nyquist_hz":
			v.NyquistHz, v.present = core.NumOr(val, 0), v.present|losslessNyquist
		case "cliff_db":
			v.CliffDB, v.present = core.NumOr(val, 0), v.present|losslessCliff
		case "hf_db":
			v.HFDB, v.present = core.NumOr(val, 0), v.present|losslessHF
		case "eff_bits":
			v.EffBits, v.present = int(core.NumOr(val, 0)), v.present|losslessEffBits
		case "channel":
			v.Channel, v.present = core.Str(val), v.present|losslessChannel
		case "channels":
			v.Channels, v.present = int(core.NumOr(val, 0)), v.present|losslessChannels
		case "bits":
			v.Bits, v.present = int(core.NumOr(val, 0)), v.present|losslessBits
		case "reasons":
			v.Reasons, v.present = stringsFromAny(val), v.present|losslessReasons
		case "sig":
			v.Sig, v.present = core.Str(val), v.present|losslessSig
		case "at":
			v.At, v.present = int64(core.NumOr(val, 0)), v.present|losslessAt
		case "analyzed_at":
			v.AnalyzedAt, v.present = core.Str(val), v.present|losslessAnalyzedAt
		default:
			v.Extra[k] = val
		}
	}
	return v, true
}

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

// typed-boundary: 无损结论旧记录/JSON 协议的字段投影
// ToMap 转成存储/旧 JSON 协议使用的字段名（snake_case）。
func (v *TrackLossless) ToMap() map[string]any {
	if v == nil {
		return nil
	}
	o := make(map[string]any, len(v.Extra)+13)
	for k, val := range v.Extra {
		o[k] = val
	}
	putS := func(k, val string, bit uint16) {
		if val != "" || v.present&bit != 0 {
			o[k] = val
		}
	}
	putN := func(k string, val float64, bit uint16) {
		if val != 0 || v.present&bit != 0 {
			o[k] = val
		}
	}
	putI := func(k string, val int, bit uint16) {
		if val != 0 || v.present&bit != 0 {
			o[k] = val
		}
	}
	putS("level", v.Level, losslessLevel)
	putN("cutoff_hz", v.CutoffHz, losslessCutoff)
	putN("nyquist_hz", v.NyquistHz, losslessNyquist)
	putN("cliff_db", v.CliffDB, losslessCliff)
	putN("hf_db", v.HFDB, losslessHF)
	putI("eff_bits", v.EffBits, losslessEffBits)
	putS("channel", v.Channel, losslessChannel)
	putI("channels", v.Channels, losslessChannels)
	putI("bits", v.Bits, losslessBits)
	if v.Reasons != nil || v.present&losslessReasons != 0 {
		reasons := v.Reasons
		if reasons == nil {
			reasons = []string{}
		}
		o["reasons"] = reasons
	}
	putS("sig", v.Sig, losslessSig)
	putI("at", int(v.At), losslessAt)
	putS("analyzed_at", v.AnalyzedAt, losslessAnalyzedAt)
	return o
}

// decodeTrackExtended 解析原 Extra 中已显式建模的字段；返回 false 表示未知字段。
func decodeTrackExtended(t *Track, k string, v any) bool {
	setStr := func(dst *string) {
		*dst = core.Str(v)
	}
	setBool := func(dst *bool) {
		*dst = core.Truthy(v)
	}
	setInt := func(dst *int64) {
		*dst = int64(core.NumOr(v, 0))
	}
	switch k {
	case "album_name":
		setStr(&t.AlbumName)
		t.present |= bitAlbumName
	case "album_display":
		setStr(&t.AlbumDisplay)
		t.present |= bitAlbumDisplay
	case "album_artist_tag":
		setStr(&t.AlbumArtistTag)
		t.present |= bitAlbumArtistTag
	case "album_artist_kind":
		setStr(&t.AlbumArtistKind)
		t.present |= bitAlbumArtistKind
	case "album_artist_share":
		t.AlbumArtistShare = core.NumOr(v, 0)
		t.present |= bitAlbumArtistShare
	case "is_single":
		setBool(&t.IsSingle)
		t.present |= bitIsSingle
	case "artist_main":
		setStr(&t.ArtistMain)
		t.present |= bitArtistMain
	case "artist_raw":
		setStr(&t.ArtistRaw)
		t.present |= bitArtistRaw
	case "artist_feat":
		t.ArtistFeat = stringsFromAny(v)
		t.present |= bitArtistFeat
	case "artist_kind":
		setStr(&t.ArtistKind)
		t.present |= bitArtistKind
	case "dir_artist":
		setStr(&t.DirArtist)
		t.present |= bitDirArtist
	case "dir_album":
		setStr(&t.DirAlbum)
		t.present |= bitDirAlbum
	case "dir_album_raw":
		setStr(&t.DirAlbumRaw)
		t.present |= bitDirAlbumRaw
	case "disc_dir":
		setStr(&t.DiscDir)
		t.present |= bitDiscDir
	case "tag_title":
		setStr(&t.TagTitle)
		t.present |= bitTagTitle
	case "tag_artist":
		setStr(&t.TagArtist)
		t.present |= bitTagArtist
	case "tag_album":
		setStr(&t.TagAlbum)
		t.present |= bitTagAlbum
	case "tag_track":
		setStr(&t.TagTrack)
		t.present |= bitTagTrack
	case "tag_source":
		setStr(&t.TagSource)
		t.present |= bitTagSource
	case "tag_writable":
		setBool(&t.TagWritable)
		t.present |= bitTagWritable
	case "cover_embedded_path":
		setStr(&t.CoverEmbeddedPath)
		t.present |= bitCoverEmbeddedPath
	case "cover_hash":
		setStr(&t.CoverHash)
		t.present |= bitCoverHash
	case "cover_embedded":
		t.CoverEmbedded = v
		t.present |= bitCoverEmbedded
	case "inline_key":
		setStr(&t.InlineKey)
		t.present |= bitInlineKey
	case "mtime":
		setInt(&t.Mtime)
		t.present |= bitMtime
	case "size":
		setInt(&t.Size)
		t.present |= bitSize
	case "sig":
		t.Sig = v
		t.present |= bitSig
	case "rules":
		setStr(&t.Rules)
		t.present |= bitRules
	case "reused":
		setBool(&t.Reused)
		t.present |= bitReused
	case "lrc_trans":
		setBool(&t.LrcTrans)
		t.present |= bitLrcTrans
	case "lrc_fp":
		setStr(&t.LrcFP)
		t.present |= bitLrcFP
	case "edited_at":
		setInt(&t.EditedAt)
		t.present |= bitEditedAt
	case "flags_at":
		setInt(&t.FlagsAt)
		t.present |= bitFlagsAt
	case "fixed_actions":
		if list, ok := v.([]any); ok {
			t.FixedActions = list
		} else if v == nil {
			t.FixedActions = nil
		} else {
			t.FixedActions = []any{v}
		}
		t.present |= bitFixedActions
	case "auto_sig":
		setStr(&t.AutoSig)
		t.present |= bitAutoSig
	case "auto_at":
		setInt(&t.AutoAt)
		t.present |= bitAutoAt
	case "auto_try":
		t.AutoTry = int(core.NumOr(v, 0))
		t.present |= bitAutoTry
	case "auto_try_sig":
		setStr(&t.AutoTrySig)
		t.present |= bitAutoTrySig
	case "notbilingual":
		setBool(&t.NotBilingual)
		t.present |= bitNotBilingual
	case "notbilingual_note":
		setStr(&t.NotBilingualNote)
		t.present |= bitNotBilingualNote
	case "perfect_note":
		setStr(&t.PerfectNote)
		t.present |= bitPerfectNote
	case "instrumental_by":
		setStr(&t.InstrumentalBy)
		t.present |= bitInstrumentalBy
	case "lyric_review":
		setStr(&t.LyricReview)
		t.present |= bitLyricReview
	case "lyric_review_code":
		setStr(&t.LyricReviewCode)
		t.present |= bitLyricReviewCode
	case "lyric_review_params":
		if m, ok := v.(map[string]any); ok {
			t.LyricReviewParams = &LyricReviewParams{
				Coverage: core.Str(m["coverage"]),
				TailGap:  core.Str(m["tail_gap"]),
			}
		} else if p, ok := v.(*LyricReviewParams); ok {
			t.LyricReviewParams = p
		}
		t.present |= bitLyricReviewParams
	case "compare":
		if m, ok := v.(map[string]any); ok {
			t.Compare = compareFromObj(m)
		}
		t.present |= bitCompare
	case "lossless":
		if v != nil {
			if l, ok := LosslessFromAny(v); ok {
				t.Lossless = l
			}
		}
		t.present |= bitLossless
	case "lrc_write_error":
		setStr(&t.LrcWriteError)
		t.present |= bitLrcWriteError
	case "issue_count":
		t.IssueCount = int(core.NumOr(v, 0))
		t.present |= bitIssueCount
	case "prev_id":
		setStr(&t.PrevID)
		t.present |= bitPrevID
	default:
		return false
	}
	return true
}

func anyFieldNonZero(v any) bool {
	if v == nil {
		return false
	}
	if s, ok := v.(string); ok {
		return s != ""
	}
	return true
}

func writeTrackExtended(t Track, o map[string]any, deep bool) {
	str := func(k, v string, bit uint64) {
		if v != "" || t.present&bit != 0 {
			o[k] = v
		}
	}
	boolean := func(k string, v bool, bit uint64) {
		if v || t.present&bit != 0 {
			o[k] = v
		}
	}
	intNum := func(k string, v int64, bit uint64) {
		if v != 0 || t.present&bit != 0 {
			o[k] = v
		}
	}
	str("album_name", t.AlbumName, bitAlbumName)
	str("album_display", t.AlbumDisplay, bitAlbumDisplay)
	str("album_artist_tag", t.AlbumArtistTag, bitAlbumArtistTag)
	str("album_artist_kind", t.AlbumArtistKind, bitAlbumArtistKind)
	if t.AlbumArtistShare != 0 || t.present&bitAlbumArtistShare != 0 {
		o["album_artist_share"] = t.AlbumArtistShare
	}
	boolean("is_single", t.IsSingle, bitIsSingle)
	str("artist_main", t.ArtistMain, bitArtistMain)
	str("artist_raw", t.ArtistRaw, bitArtistRaw)
	if t.ArtistFeat != nil || t.present&bitArtistFeat != 0 {
		if t.ArtistFeat == nil {
			o["artist_feat"] = nil
		} else {
			o["artist_feat"] = core.ToAnySlice(t.ArtistFeat)
		}
	}
	str("artist_kind", t.ArtistKind, bitArtistKind)
	str("dir_artist", t.DirArtist, bitDirArtist)
	str("dir_album", t.DirAlbum, bitDirAlbum)
	str("dir_album_raw", t.DirAlbumRaw, bitDirAlbumRaw)
	str("disc_dir", t.DiscDir, bitDiscDir)
	str("tag_title", t.TagTitle, bitTagTitle)
	str("tag_artist", t.TagArtist, bitTagArtist)
	str("tag_album", t.TagAlbum, bitTagAlbum)
	str("tag_track", t.TagTrack, bitTagTrack)
	str("tag_source", t.TagSource, bitTagSource)
	boolean("tag_writable", t.TagWritable, bitTagWritable)
	str("cover_embedded_path", t.CoverEmbeddedPath, bitCoverEmbeddedPath)
	str("cover_hash", t.CoverHash, bitCoverHash)
	if anyFieldNonZero(t.CoverEmbedded) || t.present&bitCoverEmbedded != 0 {
		if deep && t.CoverEmbedded != nil {
			o["cover_embedded"] = CloneValue(t.CoverEmbedded)
		} else {
			o["cover_embedded"] = t.CoverEmbedded
		}
	}
	str("inline_key", t.InlineKey, bitInlineKey)
	intNum("mtime", t.Mtime, bitMtime)
	intNum("size", t.Size, bitSize)
	if anyFieldNonZero(t.Sig) || t.present&bitSig != 0 {
		if deep && t.Sig != nil {
			o["sig"] = CloneValue(t.Sig)
		} else {
			o["sig"] = t.Sig
		}
	}
	str("rules", t.Rules, bitRules)
	boolean("reused", t.Reused, bitReused)
	boolean("lrc_trans", t.LrcTrans, bitLrcTrans)
	str("lrc_fp", t.LrcFP, bitLrcFP)
	intNum("edited_at", t.EditedAt, bitEditedAt)
	intNum("flags_at", t.FlagsAt, bitFlagsAt)
	if t.FixedActions != nil || t.present&bitFixedActions != 0 {
		if deep && t.FixedActions != nil {
			o["fixed_actions"] = CloneValue(t.FixedActions)
		} else {
			o["fixed_actions"] = t.FixedActions
		}
	}
	str("auto_sig", t.AutoSig, bitAutoSig)
	intNum("auto_at", t.AutoAt, bitAutoAt)
	if t.AutoTry != 0 || t.present&bitAutoTry != 0 {
		o["auto_try"] = t.AutoTry
	}
	str("auto_try_sig", t.AutoTrySig, bitAutoTrySig)
	boolean("notbilingual", t.NotBilingual, bitNotBilingual)
	str("notbilingual_note", t.NotBilingualNote, bitNotBilingualNote)
	str("perfect_note", t.PerfectNote, bitPerfectNote)
	str("instrumental_by", t.InstrumentalBy, bitInstrumentalBy)
	str("lyric_review", t.LyricReview, bitLyricReview)
	str("lyric_review_code", t.LyricReviewCode, bitLyricReviewCode)
	if t.LyricReviewParams != nil {
		p := *t.LyricReviewParams
		o["lyric_review_params"] = p
	} else if t.present&bitLyricReviewParams != 0 {
		o["lyric_review_params"] = nil
	}
	if t.Compare != nil {
		o["compare"] = t.Compare.obj(deep)
	} else if t.present&bitCompare != 0 {
		o["compare"] = nil
	}
	if t.Lossless != nil {
		lm := t.Lossless.ToMap()
		if deep {
			lm = CloneValue(lm).(map[string]any)
		}
		o["lossless"] = lm
	} else if t.present&bitLossless != 0 {
		o["lossless"] = nil
	}
	str("lrc_write_error", t.LrcWriteError, bitLrcWriteError)
	if t.IssueCount != 0 || t.present&bitIssueCount != 0 {
		o["issue_count"] = t.IssueCount
	}
	str("prev_id", t.PrevID, bitPrevID)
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
