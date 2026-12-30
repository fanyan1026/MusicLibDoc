package codec

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/presence"
)

func setTrackPresence(t *model.Track, bit uint64) {
	t.SetPresenceBits(t.PresenceBits() | bit)
}

// decodeTrackExtended 解析原 Extra 中已显式建模的字段；返回 false 表示未知字段。
func decodeTrackExtended(t *model.Track, k string, v any) bool {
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
		setTrackPresence(t, presence.TrackAlbumName)
	case "album_display":
		setStr(&t.AlbumDisplay)
		setTrackPresence(t, presence.TrackAlbumDisplay)
	case "album_artist_tag":
		setStr(&t.AlbumArtistTag)
		setTrackPresence(t, presence.TrackAlbumArtistTag)
	case "album_artist_kind":
		setStr(&t.AlbumArtistKind)
		setTrackPresence(t, presence.TrackAlbumArtistKind)
	case "album_artist_share":
		t.AlbumArtistShare = core.NumOr(v, 0)
		setTrackPresence(t, presence.TrackAlbumArtistShare)
	case "is_single":
		setBool(&t.IsSingle)
		setTrackPresence(t, presence.TrackIsSingle)
	case "artist_main":
		setStr(&t.ArtistMain)
		setTrackPresence(t, presence.TrackArtistMain)
	case "artist_raw":
		setStr(&t.ArtistRaw)
		setTrackPresence(t, presence.TrackArtistRaw)
	case "artist_feat":
		t.ArtistFeat = stringsFromAny(v)
		setTrackPresence(t, presence.TrackArtistFeat)
	case "artist_kind":
		setStr(&t.ArtistKind)
		setTrackPresence(t, presence.TrackArtistKind)
	case "dir_artist":
		setStr(&t.DirArtist)
		setTrackPresence(t, presence.TrackDirArtist)
	case "dir_album":
		setStr(&t.DirAlbum)
		setTrackPresence(t, presence.TrackDirAlbum)
	case "dir_album_raw":
		setStr(&t.DirAlbumRaw)
		setTrackPresence(t, presence.TrackDirAlbumRaw)
	case "disc_dir":
		setStr(&t.DiscDir)
		setTrackPresence(t, presence.TrackDiscDir)
	case "tag_title":
		setStr(&t.TagTitle)
		setTrackPresence(t, presence.TrackTagTitle)
	case "tag_artist":
		setStr(&t.TagArtist)
		setTrackPresence(t, presence.TrackTagArtist)
	case "tag_album":
		setStr(&t.TagAlbum)
		setTrackPresence(t, presence.TrackTagAlbum)
	case "tag_track":
		setStr(&t.TagTrack)
		setTrackPresence(t, presence.TrackTagTrack)
	case "tag_source":
		setStr(&t.TagSource)
		setTrackPresence(t, presence.TrackTagSource)
	case "tag_writable":
		setBool(&t.TagWritable)
		setTrackPresence(t, presence.TrackTagWritable)
	case "cover_embedded_path":
		setStr(&t.CoverEmbeddedPath)
		setTrackPresence(t, presence.TrackCoverEmbeddedPath)
	case "cover_hash":
		setStr(&t.CoverHash)
		setTrackPresence(t, presence.TrackCoverHash)
	case "cover_embedded":
		t.CoverEmbedded = v
		setTrackPresence(t, presence.TrackCoverEmbedded)
	case "inline_key":
		setStr(&t.InlineKey)
		setTrackPresence(t, presence.TrackInlineKey)
	case "mtime":
		setInt(&t.Mtime)
		setTrackPresence(t, presence.TrackMtime)
	case "size":
		setInt(&t.Size)
		setTrackPresence(t, presence.TrackSize)
	case "sig":
		t.Sig = v
		setTrackPresence(t, presence.TrackSig)
	case "rules":
		setStr(&t.Rules)
		setTrackPresence(t, presence.TrackRules)
	case "reused":
		setBool(&t.Reused)
		setTrackPresence(t, presence.TrackReused)
	case "lrc_trans":
		setBool(&t.LrcTrans)
		setTrackPresence(t, presence.TrackLrcTrans)
	case "lrc_fp":
		setStr(&t.LrcFP)
		setTrackPresence(t, presence.TrackLrcFP)
	case "edited_at":
		setInt(&t.EditedAt)
		setTrackPresence(t, presence.TrackEditedAt)
	case "flags_at":
		setInt(&t.FlagsAt)
		setTrackPresence(t, presence.TrackFlagsAt)
	case "fixed_actions":
		if list, ok := v.([]any); ok {
			t.FixedActions = list
		} else if v == nil {
			t.FixedActions = nil
		} else {
			t.FixedActions = []any{v}
		}
		setTrackPresence(t, presence.TrackFixedActions)
	case "auto_sig":
		setStr(&t.AutoSig)
		setTrackPresence(t, presence.TrackAutoSig)
	case "auto_at":
		setInt(&t.AutoAt)
		setTrackPresence(t, presence.TrackAutoAt)
	case "auto_try":
		t.AutoTry = int(core.NumOr(v, 0))
		setTrackPresence(t, presence.TrackAutoTry)
	case "auto_try_sig":
		setStr(&t.AutoTrySig)
		setTrackPresence(t, presence.TrackAutoTrySig)
	case "notbilingual":
		setBool(&t.NotBilingual)
		setTrackPresence(t, presence.TrackNotBilingual)
	case "notbilingual_note":
		setStr(&t.NotBilingualNote)
		setTrackPresence(t, presence.TrackNotBilingualNote)
	case "perfect_note":
		setStr(&t.PerfectNote)
		setTrackPresence(t, presence.TrackPerfectNote)
	case "instrumental_by":
		setStr(&t.InstrumentalBy)
		setTrackPresence(t, presence.TrackInstrumentalBy)
	case "lyric_review":
		setStr(&t.LyricReview)
		setTrackPresence(t, presence.TrackLyricReview)
	case "lyric_review_code":
		setStr(&t.LyricReviewCode)
		setTrackPresence(t, presence.TrackLyricReviewCode)
	case "lyric_review_params":
		if m, ok := v.(map[string]any); ok {
			t.LyricReviewParams = &model.LyricReviewParams{
				Coverage: core.Str(m["coverage"]),
				TailGap:  core.Str(m["tail_gap"]),
			}
		} else if p, ok := v.(*model.LyricReviewParams); ok {
			t.LyricReviewParams = p
		}
		setTrackPresence(t, presence.TrackLyricReviewParams)
	case "compare":
		if m, ok := v.(map[string]any); ok {
			t.Compare = compareFromObj(m)
		}
		setTrackPresence(t, presence.TrackCompare)
	case "lossless":
		if v != nil {
			if l, ok := LosslessFromAny(v); ok {
				t.Lossless = l
			}
		}
		setTrackPresence(t, presence.TrackLossless)
	case "lrc_write_error":
		setStr(&t.LrcWriteError)
		setTrackPresence(t, presence.TrackLrcWriteError)
	case "issue_count":
		t.IssueCount = int(core.NumOr(v, 0))
		setTrackPresence(t, presence.TrackIssueCount)
	case "prev_id":
		setStr(&t.PrevID)
		setTrackPresence(t, presence.TrackPrevID)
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

func writeTrackExtended(t model.Track, o map[string]any, deep bool) {
	bits := t.PresenceBits()
	str := func(k, v string, bit uint64) {
		if v != "" || bits&bit != 0 {
			o[k] = v
		}
	}
	boolean := func(k string, v bool, bit uint64) {
		if v || bits&bit != 0 {
			o[k] = v
		}
	}
	intNum := func(k string, v int64, bit uint64) {
		if v != 0 || bits&bit != 0 {
			o[k] = v
		}
	}
	str("album_name", t.AlbumName, presence.TrackAlbumName)
	str("album_display", t.AlbumDisplay, presence.TrackAlbumDisplay)
	str("album_artist_tag", t.AlbumArtistTag, presence.TrackAlbumArtistTag)
	str("album_artist_kind", t.AlbumArtistKind, presence.TrackAlbumArtistKind)
	if t.AlbumArtistShare != 0 || bits&presence.TrackAlbumArtistShare != 0 {
		o["album_artist_share"] = t.AlbumArtistShare
	}
	boolean("is_single", t.IsSingle, presence.TrackIsSingle)
	str("artist_main", t.ArtistMain, presence.TrackArtistMain)
	str("artist_raw", t.ArtistRaw, presence.TrackArtistRaw)
	if t.ArtistFeat != nil || bits&presence.TrackArtistFeat != 0 {
		if t.ArtistFeat == nil {
			o["artist_feat"] = nil
		} else {
			o["artist_feat"] = core.ToAnySlice(t.ArtistFeat)
		}
	}
	str("artist_kind", t.ArtistKind, presence.TrackArtistKind)
	str("dir_artist", t.DirArtist, presence.TrackDirArtist)
	str("dir_album", t.DirAlbum, presence.TrackDirAlbum)
	str("dir_album_raw", t.DirAlbumRaw, presence.TrackDirAlbumRaw)
	str("disc_dir", t.DiscDir, presence.TrackDiscDir)
	str("tag_title", t.TagTitle, presence.TrackTagTitle)
	str("tag_artist", t.TagArtist, presence.TrackTagArtist)
	str("tag_album", t.TagAlbum, presence.TrackTagAlbum)
	str("tag_track", t.TagTrack, presence.TrackTagTrack)
	str("tag_source", t.TagSource, presence.TrackTagSource)
	boolean("tag_writable", t.TagWritable, presence.TrackTagWritable)
	str("cover_embedded_path", t.CoverEmbeddedPath, presence.TrackCoverEmbeddedPath)
	str("cover_hash", t.CoverHash, presence.TrackCoverHash)
	if anyFieldNonZero(t.CoverEmbedded) || bits&presence.TrackCoverEmbedded != 0 {
		if deep && t.CoverEmbedded != nil {
			o["cover_embedded"] = model.CloneValue(t.CoverEmbedded)
		} else {
			o["cover_embedded"] = t.CoverEmbedded
		}
	}
	str("inline_key", t.InlineKey, presence.TrackInlineKey)
	intNum("mtime", t.Mtime, presence.TrackMtime)
	intNum("size", t.Size, presence.TrackSize)
	if anyFieldNonZero(t.Sig) || bits&presence.TrackSig != 0 {
		if deep && t.Sig != nil {
			o["sig"] = model.CloneValue(t.Sig)
		} else {
			o["sig"] = t.Sig
		}
	}
	str("rules", t.Rules, presence.TrackRules)
	boolean("reused", t.Reused, presence.TrackReused)
	boolean("lrc_trans", t.LrcTrans, presence.TrackLrcTrans)
	str("lrc_fp", t.LrcFP, presence.TrackLrcFP)
	intNum("edited_at", t.EditedAt, presence.TrackEditedAt)
	intNum("flags_at", t.FlagsAt, presence.TrackFlagsAt)
	if t.FixedActions != nil || bits&presence.TrackFixedActions != 0 {
		if deep && t.FixedActions != nil {
			o["fixed_actions"] = model.CloneValue(t.FixedActions)
		} else {
			o["fixed_actions"] = t.FixedActions
		}
	}
	str("auto_sig", t.AutoSig, presence.TrackAutoSig)
	intNum("auto_at", t.AutoAt, presence.TrackAutoAt)
	if t.AutoTry != 0 || bits&presence.TrackAutoTry != 0 {
		o["auto_try"] = t.AutoTry
	}
	str("auto_try_sig", t.AutoTrySig, presence.TrackAutoTrySig)
	boolean("notbilingual", t.NotBilingual, presence.TrackNotBilingual)
	str("notbilingual_note", t.NotBilingualNote, presence.TrackNotBilingualNote)
	str("perfect_note", t.PerfectNote, presence.TrackPerfectNote)
	str("instrumental_by", t.InstrumentalBy, presence.TrackInstrumentalBy)
	str("lyric_review", t.LyricReview, presence.TrackLyricReview)
	str("lyric_review_code", t.LyricReviewCode, presence.TrackLyricReviewCode)
	if t.LyricReviewParams != nil {
		p := *t.LyricReviewParams
		o["lyric_review_params"] = p
	} else if bits&presence.TrackLyricReviewParams != 0 {
		o["lyric_review_params"] = nil
	}
	if t.Compare != nil {
		o["compare"] = compareToMap(t.Compare, deep)
	} else if bits&presence.TrackCompare != 0 {
		o["compare"] = nil
	}
	if t.Lossless != nil {
		lm := LosslessToMap(t.Lossless)
		if deep {
			lm = model.CloneValue(lm).(map[string]any)
		}
		o["lossless"] = lm
	} else if bits&presence.TrackLossless != 0 {
		o["lossless"] = nil
	}
	str("lrc_write_error", t.LrcWriteError, presence.TrackLrcWriteError)
	if t.IssueCount != 0 || bits&presence.TrackIssueCount != 0 {
		o["issue_count"] = t.IssueCount
	}
	str("prev_id", t.PrevID, presence.TrackPrevID)
}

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

// --- verify ---

func trackVerifyFromObj(o map[string]any) *model.TrackVerify {
	if len(o) == 0 {
		return nil
	}
	v := &model.TrackVerify{}
	var bits uint8
	for k, raw := range o {
		switch k {
		case "status":
			v.Status = core.Str(raw)
			bits |= presence.VerifyStatus
		case "sim":
			v.Sim = core.NumOr(raw, 0)
			bits |= presence.VerifySim
		case "source":
			v.Source = core.Str(raw)
			bits |= presence.VerifySource
		case "detail":
			v.Detail = core.Str(raw)
			bits |= presence.VerifyDetail
		case "at":
			v.At = int64(core.NumOr(raw, 0))
			bits |= presence.VerifyAt
		case "rules":
			v.Rules = core.Str(raw)
			bits |= presence.VerifyRules
		case "sig":
			v.Sig = core.Str(raw)
			bits |= presence.VerifySig
		default:
			if v.Extra == nil {
				v.Extra = map[string]any{}
			}
			v.Extra[k] = raw
		}
	}
	v.SetPresenceBits(bits)
	return v
}

func verifyToMap(v *model.TrackVerify) map[string]any {
	if v == nil {
		return nil
	}
	o := map[string]any{}
	for k, raw := range v.Extra {
		o[k] = raw
	}
	bits := v.PresenceBits()
	if bits&presence.VerifyStatus != 0 || v.Status != "" {
		o["status"] = v.Status
	}
	if bits&presence.VerifySim != 0 || v.Sim != 0 {
		o["sim"] = v.Sim
	}
	if bits&presence.VerifySource != 0 || v.Source != "" {
		o["source"] = v.Source
	}
	if bits&presence.VerifyDetail != 0 || v.Detail != "" {
		o["detail"] = v.Detail
	}
	if bits&presence.VerifyAt != 0 || v.At != 0 {
		o["at"] = v.At
	}
	if bits&presence.VerifyRules != 0 || v.Rules != "" {
		o["rules"] = v.Rules
	}
	if bits&presence.VerifySig != 0 || v.Sig != "" {
		o["sig"] = v.Sig
	}
	return o
}

// --- manual ---

func manualFromMap(src map[string]any) *model.Manual {
	if src == nil {
		return nil
	}
	m := &model.Manual{Extra: map[string]any{}}
	var bits uint16
	for k, v := range src {
		switch k {
		case "instrumental":
			m.Instrumental, bits = core.Truthy(v), bits|presence.ManualInstrumental
		case "instrumental_at":
			m.InstrumentalAt, bits = int64(core.NumOr(v, 0)), bits|presence.ManualInstrumentalAt
		case "notbilingual":
			m.NotBilingual, bits = core.Truthy(v), bits|presence.ManualNotBilingual
		case "notbilingual_sig":
			m.NotBilingualSig, bits = core.Str(v), bits|presence.ManualNotBilingualSig
		case "notbilingual_at":
			m.NotBilingualAt, bits = int64(core.NumOr(v, 0)), bits|presence.ManualNotBilingualAt
		case "perfect":
			m.Perfect, bits = core.Truthy(v), bits|presence.ManualPerfect
		case "perfect_sig":
			m.PerfectSig, bits = core.Str(v), bits|presence.ManualPerfectSig
		case "perfect_at":
			m.PerfectAt, bits = int64(core.NumOr(v, 0)), bits|presence.ManualPerfectAt
		default:
			m.Extra[k] = v
		}
	}
	m.SetPresenceBits(bits)
	return m
}

// ManualToMap 把人工标记对象转成历史 manual 对象形状。
func ManualToMap(m *model.Manual) map[string]any {
	out := map[string]any{}
	if m == nil {
		return out
	}
	bits := m.PresenceBits()
	for k, v := range m.Extra {
		out[k] = v
	}
	putFlag := func(k string, val bool, bit uint16) {
		if val || bits&bit != 0 {
			out[k] = val
		}
	}
	putFlag("instrumental", m.Instrumental, presence.ManualInstrumental)
	if m.InstrumentalAt != 0 || bits&presence.ManualInstrumentalAt != 0 {
		out["instrumental_at"] = m.InstrumentalAt
	}
	putFlag("notbilingual", m.NotBilingual, presence.ManualNotBilingual)
	if m.NotBilingualSig != "" || bits&presence.ManualNotBilingualSig != 0 {
		out["notbilingual_sig"] = m.NotBilingualSig
	}
	if m.NotBilingualAt != 0 || bits&presence.ManualNotBilingualAt != 0 {
		out["notbilingual_at"] = m.NotBilingualAt
	}
	putFlag("perfect", m.Perfect, presence.ManualPerfect)
	if m.PerfectSig != "" || bits&presence.ManualPerfectSig != 0 {
		out["perfect_sig"] = m.PerfectSig
	}
	if m.PerfectAt != 0 || bits&presence.ManualPerfectAt != 0 {
		out["perfect_at"] = m.PerfectAt
	}
	return out
}

func manualToMap(m *model.Manual) map[string]any { return ManualToMap(m) }

// --- compare ---

func compareFromObj(o map[string]any) *model.TrackCompare {
	if o == nil {
		return nil
	}
	c := &model.TrackCompare{Extra: map[string]any{}}
	var bits uint16
	for k, v := range o {
		switch k {
		case "verdict":
			c.Verdict, bits = core.Str(v), bits|presence.CompareVerdict
		case "sig":
			c.Sig, bits = v, bits|presence.CompareSig
		case "cov":
			c.Cov, bits = core.NumOr(v, 0), bits|presence.CompareCov
		case "source":
			c.Source, bits = core.Str(v), bits|presence.CompareSource
		case "at":
			c.At, bits = int64(core.NumOr(v, 0)), bits|presence.CompareAt
		case "detail":
			c.Detail, bits = core.Str(v), bits|presence.CompareDetail
		default:
			c.Extra[k] = v
		}
	}
	c.SetPresenceBits(bits)
	return c
}

func compareToMap(c *model.TrackCompare, deep bool) map[string]any {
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
	bits := c.PresenceBits()
	putStr := func(k, v string, bit uint16) {
		if v != "" || bits&bit != 0 {
			o[k] = v
		}
	}
	putStr("verdict", c.Verdict, presence.CompareVerdict)
	putStr("source", c.Source, presence.CompareSource)
	putStr("detail", c.Detail, presence.CompareDetail)
	if c.Sig != nil || bits&presence.CompareSig != 0 {
		o["sig"] = c.Sig
	}
	if c.Cov != 0 || bits&presence.CompareCov != 0 {
		o["cov"] = c.Cov
	}
	if c.At != 0 || bits&presence.CompareAt != 0 {
		o["at"] = c.At
	}
	return o
}

// --- lossless ---

// LosslessFromAny 把旧 map / NoteParams 形态的 lossless 解析为结构体。
func LosslessFromAny(raw any) (*model.TrackLossless, bool) {
	var m map[string]any
	switch x := raw.(type) {
	case map[string]any:
		m = x
	case model.NoteParams:
		m = x
	default:
		return nil, false
	}
	if m == nil {
		return nil, false
	}
	v := &model.TrackLossless{Extra: map[string]any{}}
	var bits uint16
	for k, val := range m {
		switch k {
		case "level":
			v.Level, bits = core.Str(val), bits|presence.LosslessLevel
		case "cutoff_hz":
			v.CutoffHz, bits = core.NumOr(val, 0), bits|presence.LosslessCutoff
		case "nyquist_hz":
			v.NyquistHz, bits = core.NumOr(val, 0), bits|presence.LosslessNyquist
		case "cliff_db":
			v.CliffDB, bits = core.NumOr(val, 0), bits|presence.LosslessCliff
		case "hf_db":
			v.HFDB, bits = core.NumOr(val, 0), bits|presence.LosslessHF
		case "eff_bits":
			v.EffBits, bits = int(core.NumOr(val, 0)), bits|presence.LosslessEffBits
		case "channel":
			v.Channel, bits = core.Str(val), bits|presence.LosslessChannel
		case "channels":
			v.Channels, bits = int(core.NumOr(val, 0)), bits|presence.LosslessChannels
		case "bits":
			v.Bits, bits = int(core.NumOr(val, 0)), bits|presence.LosslessBits
		case "reasons":
			v.Reasons, bits = stringsFromAny(val), bits|presence.LosslessReasons
		case "sig":
			v.Sig, bits = core.Str(val), bits|presence.LosslessSig
		case "at":
			v.At, bits = int64(core.NumOr(val, 0)), bits|presence.LosslessAt
		case "analyzed_at":
			v.AnalyzedAt, bits = core.Str(val), bits|presence.LosslessAnalyzedAt
		default:
			v.Extra[k] = val
		}
	}
	v.SetPresenceBits(bits)
	return v, true
}

// LosslessToMap 把无损结论转成旧 JSON/存储协议的 snake_case 字段映射。
func LosslessToMap(v *model.TrackLossless) map[string]any {
	if v == nil {
		return nil
	}
	bits := v.PresenceBits()
	o := make(map[string]any, len(v.Extra)+13)
	for k, val := range v.Extra {
		o[k] = val
	}
	putS := func(k, val string, bit uint16) {
		if val != "" || bits&bit != 0 {
			o[k] = val
		}
	}
	putN := func(k string, val float64, bit uint16) {
		if val != 0 || bits&bit != 0 {
			o[k] = val
		}
	}
	putI := func(k string, val int, bit uint16) {
		if val != 0 || bits&bit != 0 {
			o[k] = val
		}
	}
	putS("level", v.Level, presence.LosslessLevel)
	putN("cutoff_hz", v.CutoffHz, presence.LosslessCutoff)
	putN("nyquist_hz", v.NyquistHz, presence.LosslessNyquist)
	putN("cliff_db", v.CliffDB, presence.LosslessCliff)
	putN("hf_db", v.HFDB, presence.LosslessHF)
	putI("eff_bits", v.EffBits, presence.LosslessEffBits)
	putS("channel", v.Channel, presence.LosslessChannel)
	putI("channels", v.Channels, presence.LosslessChannels)
	putI("bits", v.Bits, presence.LosslessBits)
	if v.Reasons != nil || bits&presence.LosslessReasons != 0 {
		reasons := v.Reasons
		if reasons == nil {
			reasons = []string{}
		}
		o["reasons"] = reasons
	}
	putS("sig", v.Sig, presence.LosslessSig)
	putI("at", int(v.At), presence.LosslessAt)
	putS("analyzed_at", v.AnalyzedAt, presence.LosslessAnalyzedAt)
	return o
}
