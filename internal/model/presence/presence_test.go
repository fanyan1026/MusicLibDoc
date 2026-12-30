package presence

import "testing"

func TestPresenceBitsAreUniqueAndLosslessAllCoversFields(t *testing.T) {
	trackBits := []uint64{
		TrackAlbumName, TrackAlbumDisplay, TrackAlbumArtistTag, TrackAlbumArtistKind, TrackAlbumArtistShare,
		TrackIsSingle, TrackArtistMain, TrackArtistRaw, TrackArtistFeat, TrackArtistKind, TrackDirArtist,
		TrackDirAlbum, TrackDirAlbumRaw, TrackDiscDir, TrackTagTitle, TrackTagArtist, TrackTagAlbum,
		TrackTagTrack, TrackTagSource, TrackTagWritable, TrackCoverEmbeddedPath, TrackCoverHash,
		TrackCoverEmbedded, TrackInlineKey, TrackMtime, TrackSize, TrackSig, TrackRules, TrackReused,
		TrackLrcTrans, TrackLrcFP, TrackEditedAt, TrackFlagsAt, TrackFixedActions, TrackAutoSig,
		TrackAutoAt, TrackAutoTry, TrackAutoTrySig, TrackNotBilingual, TrackNotBilingualNote,
		TrackPerfectNote, TrackInstrumentalBy, TrackLyricReview, TrackLyricReviewCode,
		TrackLyricReviewParams, TrackCompare, TrackLossless, TrackLrcWriteError, TrackIssueCount,
		TrackPrevID,
	}
	assertUnique(t, "Track", trackBits)
	assertUnique(t, "Verify", []uint64{uint64(VerifyStatus), uint64(VerifySim), uint64(VerifySource), uint64(VerifyDetail), uint64(VerifyAt), uint64(VerifyRules), uint64(VerifySig)})
	assertUnique(t, "Manual", []uint64{uint64(ManualInstrumental), uint64(ManualInstrumentalAt), uint64(ManualNotBilingual), uint64(ManualNotBilingualSig), uint64(ManualNotBilingualAt), uint64(ManualPerfect), uint64(ManualPerfectSig), uint64(ManualPerfectAt)})
	assertUnique(t, "Compare", []uint64{uint64(CompareVerdict), uint64(CompareSig), uint64(CompareCov), uint64(CompareSource), uint64(CompareAt), uint64(CompareDetail)})
	fields := []uint16{LosslessLevel, LosslessCutoff, LosslessNyquist, LosslessCliff, LosslessHF, LosslessEffBits, LosslessChannel, LosslessChannels, LosslessBits, LosslessReasons, LosslessSig, LosslessAt, LosslessAnalyzedAt}
	assertUnique(t, "Lossless", uint16SliceToUint64(fields))
	var all uint16
	for _, b := range fields {
		all |= b
	}
	if LosslessAll != all {
		t.Fatalf("LosslessAll=%b，期望 %b", LosslessAll, all)
	}
}

func uint16SliceToUint64(in []uint16) []uint64 {
	out := make([]uint64, len(in))
	for i, v := range in {
		out[i] = uint64(v)
	}
	return out
}

func assertUnique(t *testing.T, name string, bits []uint64) {
	t.Helper()
	seen := uint64(0)
	for i, b := range bits {
		if b == 0 {
			t.Fatalf("%s[%d] 出现零位", name, i)
		}
		if seen&b != 0 {
			t.Fatalf("%s[%d]=%b 与前面位重复", name, i, b)
		}
		seen |= b
	}
}
