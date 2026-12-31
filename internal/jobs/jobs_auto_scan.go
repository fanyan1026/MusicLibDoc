package jobs

// 全自动：选片与其他阶段的读库、扫描重扫、专辑匹配。
import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func (a *autoRun) loadSelected() bool {
	j := a.j
	// 选中范围不重扫全库：读取现有入库记录，后续阶段全部只作用于这个范围。
	j.SetStage("读取", "正在读取选中曲目…")
	a.j.tracks().Each(func(t model.Track) {
		if a.inScopeTrack(t) {
			a.source = append(a.source, t.Clone())
		}
	})
	if a.stopped() {
		a.cancel()
		return false
	}
	if len(a.source) == 0 {
		j.SetStageC("失败", "选中的曲目没有入库记录，已停止，不会回退全库", "auto_selection_missing", nil)
		j.SetSummary(model.NoteParams{"error": "album_ids/ids 没有对应曲目", "album_ids": a.albumIDs, "ids": a.trackIDs})
		j.SetStatus("error")
		return false
	}
	a.snap = &model.Library{}
	return true
}
func (a *autoRun) scanStage() bool {
	j := a.j
	j.SetStage("扫描", "正在扫描曲库…")
	scanCfg := scan.ConfigFromSnapshot(a.cfgSnap)
	scanCfg.BiMode = a.lyricOpt.Bi
	if a.dryRun {
		scanCfg.WriteInstrumentalLRC = false
	}
	// 降权要盖住扫描之后的收尾判重与写库，所以放在这里整体 defer。
	restorePrio := scan.StartScanPriority(scanCfg)
	defer restorePrio()
	// 起点按真正开始扫描（取快照）前的纳秒时刻算：排队期间的编辑已经包含在
	// 快照里，而快照期间/同秒稍后的编辑会严格晚于起点并被合并逻辑识别。
	a.scanStarted = time.Now().UnixNano()
	res := scan.ScanLibraryDeferred(scanCfg, dbScanSnapshot(), a.full, func(i, total int, p scan.Progress) {
		if total > 0 {
			tickScanProgress(j, i*30/total, p)
		}
	}, j.stopRequested, j.Logf)
	defer res.ReleaseEmbeddedCovers()
	// 取消或目录不可访问时结果残缺，绝不能写库，否则会用半份/空结果
	// 覆盖整库，丢掉未扫描曲目与人工标记。
	if a.scanAborted(res) {
		return false
	}
	return a.commitScan(scanCfg, res)
}
func (a *autoRun) scanAborted(res scan.ScanResult) bool {
	j := a.j
	if a.stopped() || res.Stopped {
		j.LogC("warn", "扫描已取消，曲库未改动，自动整理停止", "auto_organize_scan_cancelled")
		j.EmitEvent(EventStage, "auto_organize_scan_cancelled", "扫描已取消，曲库未改动，自动整理停止", nil)
		a.cancel()
		return true
	}
	if len(res.BadRoots) > 0 {
		j.LogP("error", "以下音乐目录不可访问，自动整理已停止，曲库未改动："+strings.Join(res.BadRoots, "；"),
			"auto_org_bad_roots", model.NoteParams{"roots": strings.Join(res.BadRoots, "; ")})
		j.EmitEvent(EventStage, "auto_org_bad_roots", "音乐目录不可访问，自动整理已停止",
			model.NoteParams{"roots": strings.Join(res.BadRoots, "; ")})
		j.SetSummary(model.NoteParams{"error": "音乐目录不可访问，曲库未改动", "bad_roots": res.BadRoots})
		j.SetStatus("error")
		return true
	}
	return false
}
func (a *autoRun) commitScan(scanCfg scan.Config, res scan.ScanResult) bool {
	j := a.j
	prevSnap := dbScanSnapshot()
	prevTracks := prevSnap.TrackList()
	// 与 StartScan 一致：空扫描保护必须在任何保留逻辑之前，并用本次
	// 真实扫描数判断；否则旧记录回填 tmap 后保护被掩盖，自动整理还会
	// 拿空 source 继续往下走。
	emptyRoots := suspiciousEmptyRoots(scanCfg, canonicalTopRoots(scanCfg, a.cfgSnap.MusicRoots()), prevTracks, res.Tracks, res.BadRoots)
	if a.blockEmptyScan(res, len(prevTracks), emptyRoots) {
		return false
	}
	// 正式提交前先落盘封面并得到已清理的曲目切片；dry-run 不落盘。
	var next []model.Track
	if a.dryRun {
		next = append([]model.Track(nil), res.Tracks...)
		a.source = append([]model.Track(nil), res.Tracks...)
	} else {
		var failed map[string]bool
		next, failed = prepareScanCommit(&res)
		a.failedCovers = failed
		a.source = append([]model.Track(nil), next...)
	}
	// 全自动与手动扫描使用同一条数据保护线：跳过目录和可疑空根下
	// 的旧记录都不能因为本次结果缺失而被整库替换删掉。
	next = a.preserveRecords(scanCfg, prevTracks, next, res, emptyRoots)
	// 与 StartScan 一致：自动刮削基线和无损结论跨扫描保留（含别名迁移），
	// 否则每次全自动整理都会把整库当成「新增」重新处理、丢掉无损判定。
	next = carryAutoStateTracks(next, prevTracks, res.AliasCarried, res.ChangedIDs)
	recomputeScanStats(res.Stats, next)
	// 空扫描保护（同 StartScan）已在上方保留逻辑之前判断，这里不再重复。
	lib := &model.Library{Tracks: trackIndex(next), Stats: res.Stats, Orphans: res.Orphans, Updated: time.Now().Unix()}
	a.fillAlbums(lib, prevSnap)
	if !a.dryRun && !a.persistScan(lib, res, next) {
		return false
	}
	if a.dryRun {
		if err := store.ClearScanCheckpoint(); err != nil {
			j.LogC("warn", "扫描断点清理失败："+err.Error(), "scan_checkpoint_clear_failed")
		}
	}
	// 全自动的跳过目录同样只在前端显示前 200 条，完整清单要留存；
	// dry-run 也会跳过目录，扫描诊断与是否写库无关，放在这里一并记录。
	SaveScanDiag(j.ID, j.Title, res.SkippedDirs, emptyRoots, res.BadRoots)
	a.snap = lib
	return true
}

// blockEmptyScan 处理「扫出 0 首」的保护路径：记录诊断、发事件、释放槽位。
// 返回 true 表示已拦下本次全自动整理，调用方应直接返回。
func (a *autoRun) blockEmptyScan(res scan.ScanResult, prevCount int, emptyRoots []string) bool {
	j := a.j
	if !emptyScanBlocked(len(res.Tracks), prevCount) {
		return false
	}
	SaveScanDiag(j.ID, j.Title, res.SkippedDirs, emptyRoots, res.BadRoots)
	j.LogP("warn", fmt.Sprintf("没有发现音频文件（曲库原有 %d 首），自动整理已停止，曲库保持不变。请确认音乐目录路径是否正确、目录里是否真的有音乐文件。", prevCount),
		"auto_org_no_audio_prev", model.NoteParams{"prev": prevCount})
	j.SetSummary(model.NoteParams{
		"warning": "未发现音频文件：曲库未改动", "found": 0, "previous": prevCount,
		"empty_roots": emptyRoots,
		// 与手动扫描一致：跳过目录清单要有数量与可下载入口。
		"skipped_count": len(res.SkippedDirs), "skipped_dirs": capSkippedDirs(res.SkippedDirs),
		"skipped_dirs_total": len(res.SkippedDirs),
	})
	j.SetStage("完成", "未发现音频文件 · 曲库未改动")
	j.EmitEvent(EventStage, "auto_org_no_audio_prev", "未发现音频文件：曲库未改动",
		model.NoteParams{"previous": prevCount, "count": len(res.SkippedDirs)})
	// 先释放槽位再置 done（与 StartScan 一致）：前端看到 done 立刻
	// 点扫描时不能再被 409 卡一下。releaseSlots 幂等，defer 里再调无副作用。
	a.releaseSlots()
	j.SetStatus("done")
	return true
}

func (a *autoRun) preserveRecords(scanCfg scan.Config, prevTracks, next []model.Track, res scan.ScanResult, emptyRoots []string) []model.Track {
	j := a.j
	if len(res.SkippedDirs) > 0 {
		skippedProtect := append(append([]string{}, res.SkippedDirs...), scan.AliasRoots(scanCfg, res.SkippedDirs)...)
		var kept int
		next, kept = preserveSkippedRecords(prevTracks, next, skippedProtect)
		j.LogP("warn", fmt.Sprintf("有 %d 个目录读取失败，这些目录下的 %d 首旧记录已保留",
			len(res.SkippedDirs), kept),
			"auto_org_dirs_skipped", model.NoteParams{"count": len(res.SkippedDirs), "kept": kept})
		j.EmitEvent(EventStage, "auto_org_dirs_skipped",
			fmt.Sprintf("有 %d 个目录读取失败，旧记录已保留", len(res.SkippedDirs)),
			model.NoteParams{"count": len(res.SkippedDirs), "kept": kept})
	}
	if len(emptyRoots) > 0 {
		var kept int
		next, kept = preserveSkippedRecords(prevTracks, next, scan.AliasRoots(scanCfg, emptyRoots))
		j.LogP("warn", fmt.Sprintf("有 %d 个音乐根上次有曲目、本次扫到 0 首，已保留这些根下的 %d 首旧记录：%s",
			len(emptyRoots), kept, strings.Join(emptyRoots, "；")),
			"auto_org_empty_roots", model.NoteParams{"count": len(emptyRoots), "kept": kept, "roots": strings.Join(emptyRoots, "; ")})
		j.EmitEvent(EventStage, "auto_org_empty_roots",
			fmt.Sprintf("有 %d 个音乐根上次有曲目、本次扫到 0 首", len(emptyRoots)),
			model.NoteParams{"count": len(emptyRoots), "kept": kept})
	}
	return next
}
func (a *autoRun) fillAlbums(lib *model.Library, snapAlbums *model.Library) {
	// snapAlbums 是只读快照：扫描结果只拷贝一份供后续阶段读取，不会写回活库；
	// 旧表 album_meta 与新表 albums 同 id 时以新表为准。
	next := map[string]model.Album{}
	if snapAlbums != nil {
		for k, v := range snapAlbums.AlbumMeta {
			next[k] = v
		}
		for k, v := range snapAlbums.Albums {
			next[k] = v
		}
	}
	lib.Albums = next
}
func (a *autoRun) persistScan(db *model.Library, res scan.ScanResult, tracks []model.Track) bool {
	j := a.j
	if a.stopped() {
		a.cancel()
		return false
	}
	mergeFiles, prefetched := lrcPathExistsFromPaths(a.j.tracks().CurrentLrcPaths(db), db, j.stopRequested)
	if !prefetched {
		a.cancel()
		return false
	}
	if a.stopped() {
		a.cancel()
		return false
	}
	// 封面已在 commitScan 的 prepareScanCommit 中落盘并清理；这里只做防御清理，
	// 不再产生写盘副作用（dry-run 不会进入这里）。
	dropFailedCoversFromLibrary(db, a.failedCovers)
	// 与手动扫描一致：合并放进写库锁里，基于实时曲库而非扫描后的旧快照，
	// 避免扫描/整理期间接口写入的标记或核对结果被覆盖。
	scanTracks := tracks
	if err := store.ReplaceDBWithTrackModelsMerging(db, scanTracks, res.ChangedIDs,
		func(cur, _ *model.Library) ([]model.Track, error) {
			if err := j.scanCommitGuard(); err != nil {
				return nil, err
			}
			return mergeScanWithCurrentFiles(cur.TrackList(), scanTracks, a.scanStarted, mergeFiles, res.ChangedIDs), nil
		}, func(cur, next *model.Library, ch *store.Change) error {
			if err := j.scanCommitGuard(); err != nil {
				return err
			}
			changeScanAlbums(cur, next, ch)
			changeScanMeta(cur, next, ch)
			return j.scanCommitGuard()
		}); err != nil {
		if errors.Is(err, errScanCommitAborted) {
			j.LogC("warn", "扫描已取消或扫描槽位租约已失效，曲库未改动，自动整理停止", "auto_organize_scan_cancelled")
			a.cancel()
			return false
		}
		j.LogP("error", "写入曲库失败，自动整理停止："+err.Error(),
			"auto_org_save_failed", model.NoteParams{"detail": err.Error()})
		j.SetStatus("error")
		return false
	}
	// 封面负缓存/旧目录条目已在本次扫描开始时清空，walker 已预热当前封面命中项；
	// 这里不再整表 CoverClear，避免把刚预热的首屏封面缓存一起丢掉。
	if err := store.ClearScanCheckpoint(); err != nil {
		j.LogC("warn", "曲库已更新，但扫描断点清理失败："+err.Error(), "scan_checkpoint_clear_failed")
	}
	return true
}

// ---------------- 专辑匹配 ----------------
func (a *autoRun) albumStage() bool {
	j := a.j
	if !a.doAlbumMatch {
		return true
	}
	if a.dryRun {
		j.LogC("info", "预检模式：跳过专辑匹配请求（不改专辑元数据）", "auto_organize_precheck")
		return true
	}
	if a.stopped() {
		a.cancel()
		return false
	}
	j.SetStage("匹配专辑", "正在匹配平台专辑…")
	ids := a.albumIDs
	if len(ids) == 0 {
		ids = uniqueAlbumIDs(a.source)
	}
	if len(ids) == 0 {
		return true
	}
	items, failed := albummeta.ResolveAlbums(a.rt, ids, false)
	if a.stopped() {
		a.cancel()
		return false
	}
	a.albumResolved, a.albumFailed = len(items), len(failed)
	j.LogP("info", fmt.Sprintf("专辑匹配：成功 %d 张，未匹配 %d 张；未匹配后续按单曲逐首匹配。",
		a.albumResolved, a.albumFailed),
		"auto_org_resolve_result", model.NoteParams{"ok": a.albumResolved, "bad": a.albumFailed})
	return true
}

// ---------------- 纯音乐占位 ----------------
