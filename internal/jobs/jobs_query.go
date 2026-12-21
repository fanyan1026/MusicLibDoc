package jobs

import (
	"fmt"
	"os"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/match"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// keepOldCoverOnFlushFailure 处理「复检封面读取/落盘失败」。不能简单删掉字段：
// MergeTrackSave 会把「base 有、next 没有」当成任务主动删除，连曲库里原本有效的
// 封面一起抹掉。旧封面仍在磁盘上时把字段还原成旧值，合并会保留曲库当前封面，
// 用户看到的是一张可能不够新的图，而不是 404。
// 旧路径不存在（记录本来就指向失效文件）时清空，别把 404 继续留在曲库。
func keepOldCoverOnFlushFailure(fresh, rec core.Obj) {
	old := core.Str(rec["cover_embedded_path"])
	if old != "" {
		if st, err := os.Stat(old); err == nil && st.Size() > 0 && st.Mode().IsRegular() {
			fresh["cover_embedded_path"] = old
			if oh, ok := rec["cover_hash"]; ok {
				fresh["cover_hash"] = oh
			} else {
				delete(fresh, "cover_hash")
			}
			return
		}
	}
	delete(fresh, "cover_embedded_path")
	delete(fresh, "cover_hash")
}

// RecheckTrack 等价 Python jobs._recheck：单曲复检后保留扫描阶段才有的
// 专辑/歌手归并、纯音乐标记、人工标记与联网核对结论，别被 inspect 的临时值覆盖。
func RecheckTrack(rec core.Obj, lrcPath string, cfg core.Obj) core.Obj {
	path := core.Str(rec["path"])
	hint := core.Obj{}
	if v, ok := rec["lrc_trans"].(bool); ok {
		// 来源标记要带进复检：复检只重算文件状态，不重新拉歌词，丢了它
		// 「平台明确没有译文」的降级判断就失效了。
		hint["lrc_trans"] = v
	}
	fresh := scan.InspectTrackWithHint(path, lrcPath, cfg, hint)
	audioReadFailed := scan.AudioReadFailed(fresh)
	scan.ClearAudioReadError(fresh)
	if audioReadFailed {
		// 读音频失败时 InspectTrack 只能退回文件名/目录名和空标签。这份兜底结果
		// 一旦交给 MergeTrackSave，title/artist/album/tag_*/duration 都会被覆盖成
		// 假值。整条记录按旧值原样返回，只刷新 sig（文件确实可能被移动过），
		// 让上层保存成为 no-op；等文件恢复可读后再由下一次复检更新元数据。
		out := core.Obj{}
		for k, v := range rec {
			out[k] = v
		}
		// 元数据沿旧值，但旧封面字段仍要过一遍有效文件检查：封面可能已被 GC
		// 删除或原本就是目录，不能把一条失效路径继续留在曲库。
		keepOldCoverOnFlushFailure(out, rec)
		out["sig"] = scan.TrackSig(path, scan.LrcSigArr(lrcPath), cfg)
		fix.ApplyVerdict(out, scan.RulesVer)
		return out
	}
	// 读音频成功但不是每条都带封面：此时才允许用旧封面兜底落盘失败。
	if cp := core.Str(fresh["cover_embedded_path"]); cp != "" && !scan.FlushEmbeddedCoverPath(cp) {
		// InspectTrack 的单曲路径只把新内嵌封面放进全局暂存，真正落盘要显式 flush；
		// 生产上只有扫描任务会调用 ScanResult.FlushEmbeddedCovers，单曲复检这条路
		// 不 flush 就会把「还没写出来的缓存路径」交给 SaveTrackBatch，接口随后 404。
		// 只落盘这一条记录的封面：整表 flush 会把并发请求的暂存一起消耗掉。
		keepOldCoverOnFlushFailure(fresh, rec)
	}
	for _, k := range []string{"album_id", "artist_id", "album_artist", "album_artist_kind",
		"album_artist_share", "artist_main", "artist_raw", "artist_feat", "artist_kind",
		"instrumental", "instrumental_by", "manual", "perfect", "verify", "rules",
		"fixed_actions", "prev_id", "lyric_review", "lyric_review_code", "lyric_review_params", "edited_at",
		"auto_sig", "auto_at", "auto_try", "auto_try_sig", "lrc_trans"} {
		if v, ok := rec[k]; ok {
			fresh[k] = v
		}
	}
	// scan.InspectTrack 只负责读取文件状态，不生成扫描签名；复检后必须按当前文件
	// 重新计算 sig，否则歌词/标签写完后曲库仍留着旧签名，下一次增量扫描会
	// 误判为“文件没变”，合并时也会把旧签名带回去。
	fresh["sig"] = scan.TrackSig(core.Str(rec["path"]), scan.LrcSigArr(lrcPath), cfg)
	fix.ApplyVerdict(fresh, scan.RulesVer)
	return fresh
}

func ApplyLyricReview(rec core.Obj, pr *match.PickResult) {
	if pr != nil && pr.How == "direct_lowcov" {
		rec["lyric_review"] = fmt.Sprintf("平台槽位歌词覆盖 %.0f%%、末尾空白 %.0fs，建议试听确认",
			pr.Quality.Coverage*100, pr.Quality.TailGap)
		rec["lyric_review_code"] = "lyric_review_lowcov"
		rec["lyric_review_params"] = core.Obj{
			"coverage": fmt.Sprintf("%.0f", pr.Quality.Coverage*100),
			"tail_gap": fmt.Sprintf("%.0f", pr.Quality.TailGap),
		}
		return
	}
	delete(rec, "lyric_review")
	delete(rec, "lyric_review_code")
	delete(rec, "lyric_review_params")
}

// dbSnapshot 读取一份可安全遍历的曲库快照（扫描任务在 goroutine 里跑，不能直接读活 map）。
func dbSnapshot() core.Obj {
	out := core.Obj{"tracks": core.Obj{}, "albums": core.Obj{}}
	store.DbRead(func(db core.Obj) {
		tracks := core.Obj{}
		for k, v := range store.DbTracks(db) {
			if t, ok := v.(core.Obj); ok {
				tracks[k] = core.CopyObj(t)
			}
		}
		albums := core.Obj{}
		if m, ok := db["albums"].(core.Obj); ok {
			for k, v := range m {
				if a, ok := v.(core.Obj); ok {
					albums[k] = core.CopyObj(a)
				} else {
					albums[k] = v
				}
			}
		}
		out["tracks"] = tracks
		out["albums"] = albums
		// Go 早期版本把专辑元数据写在 album_meta 键下，扫描快照必须带上，
		// 否则一次扫描就会把旧库的专辑规范名 / 平台匹配结果写成空 map。
		if v, ok := db["album_meta"]; ok {
			out["album_meta"] = v
		}
		if v, ok := db["orphans"]; ok {
			out["orphans"] = v
		}
	})
	return out
}

func parseStringList(v interface{}) []string { return core.ParseStringList(v) }

func idsInAlbums(repo library.TrackRepository, albumIDs []string) []string {
	var out []string
	for _, t := range repo.List() {
		if core.Contains(albumIDs, core.Str(t["album_id"])) {
			out = append(out, core.Str(t["id"]))
		}
	}
	return out
}

// ForgetTrackByPath 直接从曲库索引里删掉指向该路径的记录。撤销入库后库里的
// 文件已经搬回待整理目录，若等下一次扫描，曲目会以"文件不存在"的幽灵形态
// 继续留在列表里：最近入库仍显示已入库、点播放 404。只删 tracks，专辑/歌手
// 骨架留给下一次扫描重算（留着空壳比留着幽灵曲目安全）。
func ForgetTrackByPath(path string) bool {
	p := strings.TrimSpace(path)
	if p == "" {
		return false
	}
	removed := false
	err := store.DbChange(func(db core.Obj, ch *store.Change) {
		for id, v := range store.DbTracks(db) {
			rec, ok := v.(core.Obj)
			if !ok {
				continue
			}
			if core.AbsEqual(core.Str(rec["path"]), p) {
				ch.DelTrack(id)
				removed = true
			}
		}
	})
	if err != nil {
		store.Logf("WARN", "Failed to drop the track index after revert: "+err.Error())
		return false
	}
	return removed
}
