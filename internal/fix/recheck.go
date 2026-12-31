package fix

import (
	"os"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/trackstate"
)

// keepOldCoverOnFlushFailure 处理「复检封面读取/落盘失败」。不能简单删掉字段：
// MergeTrackSave 会把「base 有、next 没有」当成任务主动删除，连曲库里原本有效的
// 封面一起抹掉。旧封面仍在磁盘上时把字段还原成旧值，合并会保留曲库当前封面，
// 用户看到的是一张可能不够新的图，而不是 404。
// 旧路径不存在（记录本来就指向失效文件）时清空，别把 404 继续留在曲库。
func keepOldCoverOnFlushFailure(fresh *model.Track, rec model.Track) {
	old := rec.CoverEmbeddedPath
	if old != "" {
		if st, err := os.Stat(old); err == nil && st.Size() > 0 && st.Mode().IsRegular() {
			fresh.ClearCoverRef()
			if rec.CoverHash != "" {
				fresh.SetCoverRef(old, rec.CoverHash)
			} else {
				fresh.CoverEmbeddedPath = old
			}
			return
		}
	}
	fresh.ClearCoverRef()
}

// RecheckTrack 在单曲复检后保留扫描阶段才有的
// 专辑/歌手归并、纯音乐标记、人工标记与联网核对结论，别被 inspect 的临时值覆盖。
func RecheckTrack(rec model.Track, lrcPath string, cfg model.LyricConfig) model.Track {
	path := rec.Path
	scanCfg := scan.Config{BiMode: cfg.Bi, WriteInstrumentalLRC: cfg.WriteInstrumentalLRC}
	hint := scan.InspectHint{}
	if rec.HasLrcTrans() {
		// 来源标记要带进复检：复检只重算文件状态，不重新拉歌词，丢了它
		// 「平台明确没有译文」的降级判断就失效了。
		hint = scan.InspectHint{LrcTransKnown: true, LrcTrans: rec.LrcTrans}
	}
	fresh := scan.InspectTrackWithHint(path, lrcPath, scanCfg, hint)
	audioReadFailed := scan.AudioReadFailed(fresh)
	scan.ClearAudioReadError(&fresh)
	if audioReadFailed {
		// 读音频失败时 InspectTrack 只能退回文件名/目录名和空标签。这份兜底结果
		// 一旦交给 MergeTrackSave，title/artist/album/tag_*/duration 都会被覆盖成
		// 假值。整条记录按旧值原样返回，只刷新 sig（文件确实可能被移动过），
		// 让上层保存成为 no-op；等文件恢复可读后再由下一次复检更新元数据。
		out := rec.Clone()
		// 元数据沿旧值，但旧封面字段仍要过一遍有效文件检查：封面可能已被 GC
		// 删除或原本就是目录，不能把一条失效路径继续留在曲库。
		keepOldCoverOnFlushFailure(&out, rec)
		out.Sig = scan.TrackSig(path, scan.LrcSigArr(lrcPath), scanCfg)
		// Rules 属于文件派生字段：即使音频不可读也应标记为当前规则版本，
		// 不能沿用旧记录的版本号。
		out.Rules = scan.RulesVer
		trackstate.ApplyVerdict(&out, scan.RulesVer)
		return out
	}
	// 读音频成功但不是每条都带封面：此时才允许用旧封面兜底落盘失败。
	if cp := fresh.CoverEmbeddedPath; cp != "" && !scan.FlushEmbeddedCoverPath(cp) {
		// InspectTrack 的单曲路径只把新内嵌封面放进全局暂存，真正落盘要显式 flush；
		// 生产上只有扫描任务会调用 ScanResult.FlushEmbeddedCovers，单曲复检这条路
		// 不 flush 就会把「还没写出来的缓存路径」交给 SaveTrackBatch，接口随后 404。
		// 只落盘这一条记录的封面：整表 flush 会把并发请求的暂存一起消耗掉。
		keepOldCoverOnFlushFailure(&fresh, rec)
	}
	restored := fresh.Clone()
	carryRecheckState(rec, &restored)
	// Rules 由本次复检的规则版本决定，不继承旧值；其余文件派生字段来自 fresh。
	restored.Rules = scan.RulesVer
	// 复检可能换了歌词文件：人工标记需按当前歌词指纹重新判定是否失效，
	// 不能把旧的「非双语 / 已处理」原样挂回去。
	trackstate.ApplyManual(&restored, nil, restored.ManualState)
	// scan.InspectTrack 只负责读取文件状态，不生成扫描签名；复检后必须按当前文件
	// 重新计算 sig，否则歌词/标签写完后曲库仍留着旧签名，下一次增量扫描会
	// 误判为“文件没变”，合并时也会把旧签名带回去。
	restored.Sig = scan.TrackSig(path, scan.LrcSigArr(lrcPath), scanCfg)
	trackstate.ApplyVerdict(&restored, scan.RulesVer)
	trackstate.ApplyCompare(&restored, scan.RulesVer)
	return restored
}

// carryRecheckState 保留旧记录里“不可由当前歌词重新推导”的原始状态：
// 归并/展示字段、人工声明（ManualState）、联网核对/歌词比对/无损结论、
// 操作戳、Extra 与任务运行字段。Perfect/NotBilingual/Instrumental 等布尔
// 派生标记不在这里手工复制，统一交给 ApplyManual/ApplyVerdict/ApplyCompare
// 按当前歌词指纹与规则版本重新生成，避免旧标记在歌词已变时被错误复活。
func carryRecheckState(src model.Track, dst *model.Track) {
	if src.AlbumID != "" {
		dst.AlbumID = src.AlbumID
	}
	if src.ArtistID != "" {
		dst.ArtistID = src.ArtistID
	}
	if src.AlbumArtist != "" {
		dst.AlbumArtist = src.AlbumArtist
	}
	if src.Verify != nil {
		dst.SetVerify(src.Verify.Clone())
	}
	if src.Compare != nil {
		dst.SetCompare(src.Compare.Clone())
	}
	if src.Lossless != nil {
		dst.SetLossless(src.Lossless.Clone())
	}
	if src.HasFlagsAt() {
		dst.SetFlagsAt(src.FlagsAt)
	}
	if src.ManualState != nil {
		dst.ManualState = src.ManualState.Clone()
	} else if src.Manual || src.Instrumental || src.Perfect || src.NotBilingual {
		// 旧库只有顶层人工标记、没有 ManualState（也就没有歌词指纹）：按旧行为
		// 原样保留，避免升级后一次复检顺手清空用户多年积累的人工声明；只有
		// 存在 ManualState 时才按当前歌词指纹重新判定失效。
		dst.Manual = src.Manual
		dst.Instrumental = src.Instrumental
		dst.InstrumentalBy = src.InstrumentalBy
		dst.Perfect = src.Perfect
		dst.PerfectNote = src.PerfectNote
		dst.NotBilingual = src.NotBilingual
		dst.NotBilingualNote = src.NotBilingualNote
	}
	if src.Extra != nil {
		dst.Extra = model.CloneValue(src.Extra).(map[string]any)
	}
	if src.AlbumArtistKind != "" {
		dst.SetAlbumArtistKind(src.AlbumArtistKind)
	}
	if src.AlbumArtistShare != 0 {
		dst.SetAlbumArtistShare(src.AlbumArtistShare)
	}
	if src.ArtistMain != "" {
		dst.ArtistMain = src.ArtistMain
	}
	if src.ArtistRaw != "" {
		dst.ArtistRaw = src.ArtistRaw
	}
	if src.ArtistFeat != nil {
		dst.ArtistFeat = append([]string(nil), src.ArtistFeat...)
	}
	if src.ArtistKind != "" {
		dst.ArtistKind = src.ArtistKind
	}
	if src.FixedActions != nil {
		dst.FixedActions = model.CloneValue(src.FixedActions).([]any)
	}
	if src.PrevID != "" {
		dst.PrevID = src.PrevID
	}
	if src.LyricReview != "" {
		dst.LyricReview = src.LyricReview
	}
	if src.LyricReviewCode != "" {
		dst.LyricReviewCode = src.LyricReviewCode
	}
	if src.LyricReviewParams != nil {
		p := *src.LyricReviewParams
		dst.LyricReviewParams = &p
	}
	if src.EditedAt != 0 {
		dst.EditedAt = src.EditedAt
	}
	if src.AutoSig != "" {
		dst.AutoSig = src.AutoSig
	}
	if src.AutoAt != 0 {
		dst.AutoAt = src.AutoAt
	}
	if src.AutoTry != 0 {
		dst.AutoTry = src.AutoTry
	}
	if src.AutoTrySig != "" {
		dst.AutoTrySig = src.AutoTrySig
	}
	if src.HasLrcTrans() {
		dst.SetLrcTrans(src.LrcTrans)
	}
}
