// Package presence 定义 model 旧记录编解码使用的出现位掩码。
//
// 出现位记录“旧 map 里出现过这个键”，用于保持历史空字符串/false/0 键的
// JSON/SQLite 往返形状。这些位不落库、不输出 JSON，只由 internal/model/codec
// 的编解码与状态 setter 桥接维护。放到独立叶子包是为了让 model 与 codec
// 共享同一份位定义而不产生 import 环；待 R5 状态拆分完成后出现位将随
// TrackRecord 迁移，届时删除本包。
package presence

// Track 的出现位（按 model.Track 字段解码顺序编号，不能重排）。
const (
	TrackAlbumName uint64 = 1 << iota
	TrackAlbumDisplay
	TrackAlbumArtistTag
	TrackAlbumArtistKind
	TrackAlbumArtistShare
	TrackIsSingle
	TrackArtistMain
	TrackArtistRaw
	TrackArtistFeat
	TrackArtistKind
	TrackDirArtist
	TrackDirAlbum
	TrackDirAlbumRaw
	TrackDiscDir
	TrackTagTitle
	TrackTagArtist
	TrackTagAlbum
	TrackTagTrack
	TrackTagSource
	TrackTagWritable
	TrackCoverEmbeddedPath
	TrackCoverHash
	TrackCoverEmbedded
	TrackInlineKey
	TrackMtime
	TrackSize
	TrackSig
	TrackRules
	TrackReused
	TrackLrcTrans
	TrackLrcFP
	TrackEditedAt
	TrackFlagsAt
	TrackFixedActions
	TrackAutoSig
	TrackAutoAt
	TrackAutoTry
	TrackAutoTrySig
	TrackNotBilingual
	TrackNotBilingualNote
	TrackPerfectNote
	TrackInstrumentalBy
	TrackLyricReview
	TrackLyricReviewCode
	TrackLyricReviewParams
	TrackCompare
	TrackLossless
	TrackLrcWriteError
	TrackIssueCount
	TrackPrevID
)

// TrackVerify 的出现位。
const (
	VerifyStatus uint8 = 1 << iota
	VerifySim
	VerifySource
	VerifyDetail
	VerifyAt
	VerifyRules
	VerifySig
)

// Manual 的出现位。
const (
	ManualInstrumental uint16 = 1 << iota
	ManualInstrumentalAt
	ManualNotBilingual
	ManualNotBilingualSig
	ManualNotBilingualAt
	ManualPerfect
	ManualPerfectSig
	ManualPerfectAt
)

// TrackCompare 的出现位。
const (
	CompareVerdict uint16 = 1 << iota
	CompareSig
	CompareCov
	CompareSource
	CompareAt
	CompareDetail
)

// TrackLossless 的出现位。
const (
	LosslessLevel uint16 = 1 << iota
	LosslessCutoff
	LosslessNyquist
	LosslessCliff
	LosslessHF
	LosslessEffBits
	LosslessChannel
	LosslessChannels
	LosslessBits
	LosslessReasons
	LosslessSig
	LosslessAt
	LosslessAnalyzedAt
	LosslessAll = LosslessLevel | LosslessCutoff | LosslessNyquist | LosslessCliff | LosslessHF |
		LosslessEffBits | LosslessChannel | LosslessChannels | LosslessBits | LosslessReasons |
		LosslessSig | LosslessAt | LosslessAnalyzedAt
)
