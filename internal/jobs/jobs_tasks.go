package jobs

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/match"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// ---------------- 全自动 ----------------

func StartAuto(req core.Obj, title string) *Job {
	if !AutoJobBusy.CompareAndSwap(false, true) {
		return nil
	}
	// 全自动和扫描共用重任务槽位。全自动可能重新扫描、批量写歌词/标签，
	// 不能与扫描或另一个全自动并行。
	if !ScanJobBusy.CompareAndSwap(false, true) {
		AutoJobBusy.Store(false)
		return nil
	}
	// 前端启动任务时标题已按当前语言翻译过；后端自动触发的任务只能给中文
	// 兜底，动态标题用 title_code/title_params 让英文界面也能翻。
	titleParams, _ := req["title_params"].(core.Obj)
	j := NewJobC(core.OrDefault(title, "全自动整理"), "auto", core.Str(req["title_code"]), titleParams)
	// 全自动按 0-100 的百分比上报；不设置 total 会让前端一直按 0% 渲染。
	j.SetTotal(100)
	j.HoldsAutoSlot.Store(true)
	j.HoldsScanSlot.Store(true)
	return Default.Submit(j, func(j *Job) {
		// 与扫描槽位同理：正常完成/取消会提前释放槽位让自动刮削接上，
		// defer 不能再次无条件 Store(false)，否则会清掉后来任务持有的槽位。
		var slotsReleased atomic.Bool
		releaseSlots := func() {
			if slotsReleased.CompareAndSwap(false, true) {
				j.ReleaseQueuedSlots()
			}
		}
		defer releaseSlots()
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		full := boolReq(req, "full", false)
		albumIDs := parseStringList(req["album_ids"])
		trackIDs := parseStringList(req["ids"])
		scoped := len(albumIDs) > 0 || len(trackIDs) > 0
		dryRun := boolReq(req, "dry_run", false)
		doDownload := boolReq(req, "download", true)
		doLocalFix := boolReq(req, "local_fix", true)
		doTagFix := boolReq(req, "tag_fix", store.CfgBool(store.LoadConfig(), "tag_write")) // 默认尊重全局 tag_write 设置；前端显式传 tag_fix 可覆盖
		doAlbumMatch := boolReq(req, "album_match", true)
		doInstrumental := boolReq(req, "instrumental", true)
		// 自动整理落位的曲目：路径由整理决定，自动流程只补歌词，不写标签、不改名。
		ownedPaths, ownedErr := organizeOwnedPaths()
		if ownedErr != nil {
			// 账本读不出时无法判断哪些路径由整理决定：自动改名一律跳过。
			// 以前这里返回空集合，护栏静默失效，整理好的目录会被按标签重排冲掉。
			Logf("WARN", "Intake ledger unavailable; skipping all automatic renames: "+ownedErr.Error())
		}
		lyricOpt := core.LyricOptionsFromReq(req)
		cfg["bi"] = lyricOpt.Bi
		if _, ok := req["fill_meta"].(bool); !ok {
			lyricOpt.FillMeta = true
		}
		inScope := func(t core.Obj) bool {
			if len(albumIDs) > 0 && contains(albumIDs, core.Str(t["album_id"])) {
				return true
			}
			if len(trackIDs) > 0 && contains(trackIDs, core.Str(t["id"])) {
				return true
			}
			return len(albumIDs) == 0 && len(trackIDs) == 0
		}

		var source []core.Obj
		var snap core.Obj
		var scanStarted int64
		// 非预检模式在扫描/占位写入之后重新读取当前曲库，避免继续用进入任务时的
		// 旧快照做下载/修复判断：用户在本任务运行期间打的纯音乐、人工处理或
		// 新写入的歌词，必须立刻影响后续阶段，不能被旧快照覆盖。
		refreshSource := func() {
			if dryRun {
				return
			}
			fresh := TrackList()
			if scoped {
				keep := make([]core.Obj, 0, len(fresh))
				for _, t := range fresh {
					if inScope(t) {
						keep = append(keep, t)
					}
				}
				source = keep
				return
			}
			source = fresh
		}
		instrumentalDone, saveFailed := 0, 0
		got, axisGot, plannedDownload := 0, 0, 0
		downloadFailed := 0
		fixed, formatted := 0, 0
		tagged, covers := 0, 0
		albumResolved, albumFailed := 0, 0
		// 取消时也要保留已经完成的数量，前端不能只看到一个空洞的“已取消”。
		setAutoCancelled := func() {
			scopeTracks := 0
			for _, t := range source {
				if inScope(t) {
					scopeTracks++
				}
			}
			j.SetSummary(core.Obj{
				"tracks": scopeTracks, "downloaded": got, "axis_downloaded": axisGot,
				"planned_download": plannedDownload, "fixed": fixed, "formatted": formatted,
				"instrumental": instrumentalDone, "album_resolved": albumResolved,
				"album_failed": albumFailed, "tagged": tagged, "covers": covers,
				"download_failed": downloadFailed,
				"save_failed":     saveFailed, "dry_run": dryRun, "cancelled": true,
			})
			releaseSlots()
			j.SetStatus("cancelled")
		}
		if scoped {
			// 选中范围不重扫全库：读取现有入库记录，后续阶段全部只作用于这个范围。
			j.SetStage("读取", "正在读取选中曲目…")
			for _, t := range TrackList() {
				if inScope(t) {
					source = append(source, t)
				}
			}
			if j.Cancelled() {
				setAutoCancelled()
				return
			}
			if len(source) == 0 {
				j.SetStageC("失败", "选中的曲目没有入库记录，已停止，不会回退全库", "auto_selection_missing", nil)
				j.SetSummary(core.Obj{"error": "album_ids/ids 没有对应曲目", "album_ids": albumIDs, "ids": trackIDs})
				j.SetStatus("error")
				return
			}
			snap = core.Obj{}
		} else {
			j.SetStage("扫描", "正在扫描曲库…")
			scanStarted = time.Now().Unix()
			scanCfg := core.CloneObj(cfg)
			scanCfg["bi"] = lyricOpt.Bi
			if dryRun {
				scanCfg["write_instrumental_lrc"] = false
			}
			res := scan.ScanLibraryDeferred(scanCfg, dbSnapshot(), full, func(i, total int, p scan.Progress) {
				if total > 0 {
					tickScanProgress(j, i*30/total, p)
				}
			}, j.Cancelled)
			defer res.ReleaseEmbeddedCovers()
			// 取消或目录不可访问时结果残缺，绝不能写库，否则会用半份/空结果
			// 覆盖整库，丢掉未扫描曲目与人工标记。
			if j.Cancelled() || res.Stopped {
				j.LogC("warn", "扫描已取消，曲库未改动，自动整理停止", "auto_organize_scan_cancelled")
				setAutoCancelled()
				return
			}
			if len(res.BadRoots) > 0 {
				j.LogP("error", "以下音乐目录不可访问，自动整理已停止，曲库未改动："+strings.Join(res.BadRoots, "；"),
					"auto_org_bad_roots", core.Obj{"roots": strings.Join(res.BadRoots, "; ")})
				j.SetSummary(core.Obj{"error": "音乐目录不可访问，曲库未改动", "bad_roots": res.BadRoots})
				j.SetStatus("error")
				return
			}
			source = res.Tracks
			db := core.Obj{"tracks": core.Obj{}, "stats": res.Stats, "orphans": res.Orphans, "updated": time.Now().Unix()}
			tmap := core.Obj{}
			for _, t := range res.Tracks {
				tmap[core.Str(t["id"])] = t
			}
			prevTracks := store.DbTracks(dbSnapshot())
			// 与 StartScan 一致：空扫描保护必须在任何保留逻辑之前，并用本次
			// 真实扫描数判断；否则旧记录回填 tmap 后保护被掩盖，自动整理还会
			// 拿空 source 继续往下走。
			emptyRoots := SuspiciousEmptyRootsWithAliases(scanCfg, CanonicalTopRoots(scanCfg, store.MusicDirs(scanCfg)), prevTracks, res.Tracks, res.BadRoots)
			if EmptyScanBlocked(len(res.Tracks), len(prevTracks)) {
				SaveScanDiag(j.ID, j.Title, res.SkippedDirs, emptyRoots, res.BadRoots)
				j.LogP("warn", fmt.Sprintf("没有发现音频文件（曲库原有 %d 首），自动整理已停止，曲库保持不变。请确认音乐目录路径是否正确、目录里是否真的有音乐文件。", len(prevTracks)),
					"auto_org_no_audio_prev", core.Obj{"prev": len(prevTracks)})
				j.SetSummary(core.Obj{
					"warning": "未发现音频文件：曲库未改动", "found": 0, "previous": len(prevTracks),
					"empty_roots": emptyRoots,
					// 与手动扫描一致：跳过目录清单要有数量与可下载入口。
					"skipped_count": len(res.SkippedDirs), "skipped_dirs": capSkippedDirs(res.SkippedDirs),
					"skipped_dirs_total": len(res.SkippedDirs),
				})
				j.SetStage("完成", "未发现音频文件 · 曲库未改动")
				// 先释放槽位再置 done（与 StartScan 一致）：前端看到 done 立刻
				// 点扫描时不能再被 409 卡一下。releaseSlots 幂等，defer 里再调无副作用。
				releaseSlots()
				j.SetStatus("done")
				return
			}
			// 全自动与手动扫描使用同一条数据保护线：跳过目录和可疑空根下
			// 的旧记录都不能因为本次结果缺失而被整库替换删掉。
			if len(res.SkippedDirs) > 0 {
				skippedProtect := append(append([]string{}, res.SkippedDirs...), scan.AliasRoots(scanCfg, res.SkippedDirs)...)
				kept := PreserveSkippedRecords(prevTracks, tmap, skippedProtect)
				j.LogP("warn", fmt.Sprintf("有 %d directories读取失败，这些目录下的 %d 首旧记录已保留",
					len(res.SkippedDirs), kept),
					"auto_org_dirs_skipped", core.Obj{"count": len(res.SkippedDirs), "kept": kept})
			}
			if len(emptyRoots) > 0 {
				kept := PreserveSkippedRecords(prevTracks, tmap, scan.AliasRoots(scanCfg, emptyRoots))
				j.LogP("warn", fmt.Sprintf("有 %d 个音乐根上次有曲目、本次扫到 0 首，已保留这些根下的 %d 首旧记录：%s",
					len(emptyRoots), kept, strings.Join(emptyRoots, "；")),
					"auto_org_empty_roots", core.Obj{"count": len(emptyRoots), "kept": kept, "roots": strings.Join(emptyRoots, "; ")})
			}
			// 与 StartScan 一致：自动刮削基线跨扫描保留，否则每次全自动整理
			// 都会把整库当成「新增」重新处理，重试计数也被清零。
			for id, tv := range tmap {
				t, _ := tv.(core.Obj)
				old, _ := prevTracks[id].(core.Obj)
				if t == nil || old == nil {
					continue
				}
				for _, k := range []string{"auto_sig", "auto_at", "auto_try", "auto_try_sig"} {
					if v, ok := old[k]; ok {
						t[k] = v
					}
				}
			}
			// 空扫描保护（同 StartScan）已在上方保留逻辑之前判断，这里不再重复。
			db["tracks"] = tmap
			snapAlbums := dbSnapshot()
			m, _ := snapAlbums["albums"].(core.Obj)
			if len(m) == 0 {
				if legacy, ok := snapAlbums["album_meta"].(core.Obj); ok && len(legacy) > 0 {
					m = legacy
				}
			}
			if m == nil {
				m = core.Obj{}
			}
			db["albums"] = m
			if !dryRun {
				if j.Cancelled() {
					setAutoCancelled()
					return
				}
				mergeFiles, prefetched := LrcPathExists(dbSnapshot(), db, j.Cancelled)
				if !prefetched {
					setAutoCancelled()
					return
				}
				if j.Cancelled() {
					setAutoCancelled()
					return
				}
				// dry-run 不进入这里，因此不会写封面；正式提交前才统一落盘。
				res.FlushEmbeddedCovers()
				if err := store.ReplaceDBWithMerge(db, func(cur, next core.Obj) {
					MergeScanWithCurrentFiles(cur, next, scanStarted, mergeFiles)
				}); err != nil {
					j.LogP("error", "写入曲库失败，自动整理停止："+err.Error(),
						"auto_org_save_failed", core.Obj{"detail": err.Error()})
					j.SetStatus("error")
					return
				}
				scan.LibraryCache.Reset()
				// 与 StartScan / StartWatchScan 一致：本次可能写入了新的内嵌封面，
				// 必须清掉「无内嵌封面 / 读取失败」等负缓存，否则旧结论会继续
				// 让 /api/cover 走兜底或直接跳过新封面。
				scan.CoverClear()
			}
			// 全自动的跳过目录同样只在前端显示前 200 条，完整清单要留存；
			// dry-run 也会跳过目录，扫描诊断与是否写库无关，放在这里一并记录。
			SaveScanDiag(j.ID, j.Title, res.SkippedDirs, emptyRoots, res.BadRoots)
			snap = db
		}

		// 专辑级匹配：自动流程自己先做；失败不影响后续逐首兜底。
		if doAlbumMatch {
			if dryRun {
				j.LogC("info", "预检模式：跳过专辑匹配请求（不改专辑元数据）", "auto_organize_precheck")
			} else {
				if j.Cancelled() {
					setAutoCancelled()
					return
				}
				j.SetStage("匹配专辑", "正在匹配平台专辑…")
				ids := albumIDs
				if len(ids) == 0 {
					ids = uniqueAlbumIDs(source)
				}
				if len(ids) > 0 {
					items, failed := albummeta.ResolveAlbums(cfg, ids, false)
					if j.Cancelled() {
						setAutoCancelled()
						return
					}
					albumResolved, albumFailed = len(items), len(failed)
					j.LogP("info", fmt.Sprintf("专辑匹配：成功 %d 张，未匹配 %d 张；未匹配后续按单曲逐首匹配。",
						albumResolved, albumFailed),
						"auto_org_resolve_result", core.Obj{"ok": albumResolved, "bad": albumFailed})
				}
			}
		}

		tmap := core.Obj{}
		for _, t := range source {
			tmap[core.Str(t["id"])] = t
		}
		getRec := func(id string) core.Obj {
			if !dryRun {
				// 非预检模式只读当前曲库。改名/换路径后不能再用进入任务时的旧的
				// tmap，否则后续「统一格式」「标签」会按旧 ID/旧路径操作。
				return TrackByID(id)
			}
			if t, ok := tmap[id].(core.Obj); ok {
				return t
			}
			return nil
		}

		// 纯音乐：按名称识别后统一写占位歌词（预检不写）。
		refreshSource()
		if doInstrumental {
			j.SetStage("纯音乐", "正在处理纯音乐占位歌词…")
			pendingInst := []core.Obj{}
			pendingInstBase := []core.Obj{}
			for _, t := range source {
				if j.Cancelled() {
					break
				}
				if !inScope(t) {
					continue
				}
				if b, _ := t["instrumental"].(bool); b && core.Str(t["lrc_path"]) == "" {
					if dryRun {
						instrumentalDone++
						j.LogP("info", core.Str(t["name"])+"：预检可写纯音乐占位歌词",
							"inst_precheck", core.Obj{"name": core.Str(t["name"])})
						continue
					}
					rec := getRec(core.Str(t["id"]))
					if rec == nil {
						continue
					}
					// 任务运行期间人工改了标记或已经补了歌词，按当前记录为准。
					if b, _ := rec["instrumental"].(bool); !b || core.Str(rec["lrc_path"]) != "" {
						continue
					}
					base := CopyObj(rec)
					if p := fix.WritePlaceholder(rec); p != "" {
						rec["lrc_path"] = p
						rec["lrc_name"] = core.LrcNameOf(p)
						pendingInst = append(pendingInst, rec)
						pendingInstBase = append(pendingInstBase, base)
						j.LogP("info", core.Str(rec["name"])+"：已写纯音乐占位歌词",
							"inst_written", core.Obj{"name": core.Str(rec["name"])})
					} else {
						j.LogP("warn", core.Str(rec["name"])+"：纯音乐占位歌词写入失败（目录可能无写权限）",
							"inst_write_failed", core.Obj{"name": core.Str(rec["name"])})
					}
				}
			}
			if len(pendingInst) > 0 {
				if err := SaveTrackBatch(pendingInst, pendingInstBase); err != nil {
					saveFailed += len(pendingInst)
					j.LogP("error", fmt.Sprintf("纯音乐占位：%d 首曲库保存失败：%s", len(pendingInst), err.Error()),
						"inst_save_failed", core.Obj{"n": len(pendingInst), "detail": err.Error()})
				} else {
					instrumentalDone += len(pendingInst)
				}
			}
			if j.Cancelled() {
				setAutoCancelled()
				return
			}
		}

		// 下载：缺歌词 + 已有歌词但没有可用时间轴（平台有轴就补轴）。
		refreshSource()
		downloads := []string{}
		if doDownload {
			for _, t := range source {
				if !inScope(t) {
					continue
				}
				if b, _ := t["instrumental"].(bool); b {
					continue
				}
				if core.Str(t["lrc_path"]) == "" {
					downloads = append(downloads, core.Str(t["id"]))
					continue
				}
				if !fix.LyricLocked(t) && localTimelineMissing(t) {
					downloads = append(downloads, core.Str(t["id"]))
				}
			}
		}
		// 全自动管线天生是批量（整库/整范围跑），不做逐文件留底。
		if doDownload {
			j.SetStageC("下载", fmt.Sprintf("正在匹配 %d 首歌词…", len(downloads)), "lyrics_match_start", core.Obj{"n": len(downloads)})
			pendingDl := []core.Obj{}
			pendingDlBase := []core.Obj{}
			pendingGot, pendingAxis := 0, 0
			flushDl := func() {
				if len(pendingDl) == 0 {
					return
				}
				if err := SaveTrackBatch(pendingDl, pendingDlBase); err != nil {
					saveFailed += len(pendingDl)
					j.LogP("error", fmt.Sprintf("自动补歌词：%d 首曲库保存失败：%s", len(pendingDl), err.Error()),
						"auto_lyrics_save_failed", core.Obj{"n": len(pendingDl), "detail": err.Error()})
				} else {
					got += pendingGot
					axisGot += pendingAxis
				}
				pendingDl = nil
				pendingDlBase = nil
				pendingGot, pendingAxis = 0, 0
			}
			for i, id := range downloads {
				if j.Cancelled() {
					flushDl()
					setAutoCancelled()
					return
				}
				rec := getRec(id)
				if rec == nil {
					continue
				}
				// 队列是按旧快照筛出来的；真正下载前必须再按当前记录确认一次，
				// 防止把用户刚标记的纯音乐/已处理歌词或刚补好的歌词覆盖掉。
				if b, _ := rec["instrumental"].(bool); b {
					continue
				}
				if fix.LyricLocked(rec) {
					continue
				}
				if core.Str(rec["lrc_path"]) != "" && !localTimelineMissing(rec) {
					continue
				}
				base := CopyObj(rec)
				j.Tick(30+i*30/core.MaxInt(1, len(downloads)), core.Str(rec["name"]))
				pr := match.ChooseForTrack(rec, cfg, j.Logf)
				if pr != nil && pr.Err != nil {
					j.LogP("warn", core.Str(rec["name"])+"：平台取词失败（网络/风控），本次跳过，可重试："+pr.Err.Error(),
						"auto_lyrics_platform_failed", core.Obj{"name": core.Str(rec["name"]), "detail": pr.Err.Error()})
					continue
				}
				if pr == nil || pr.Text == "" {
					continue
				}
				parsed := core.ParseText(core.NormalizeText(pr.Text))
				if !parsed.HasTimeline || len(parsed.Entries) == 0 {
					j.LogP("warn", core.Str(rec["name"])+"：平台候选没有时间轴，跳过",
						"auto_lyrics_no_timeline", core.Obj{"name": core.Str(rec["name"])})
					continue
				}
				hadLrc := core.Str(rec["lrc_path"]) != ""
				if dryRun {
					plannedDownload++
					if hadLrc {
						j.LogP("info", fmt.Sprintf("%s：预检可补时间轴（%s，%s），未写入", core.Str(rec["name"]), pr.Cand.Source, pr.How),
							"auto_lyrics_precheck_timeline", core.Obj{"name": core.Str(rec["name"]), "source": pr.Cand.Source, "how": pr.How})
					} else {
						j.LogP("info", fmt.Sprintf("%s：预检可补歌词（%s，%s），未写入", core.Str(rec["name"]), pr.Cand.Source, pr.How),
							"auto_lyrics_precheck", core.Obj{"name": core.Str(rec["name"]), "source": pr.Cand.Source, "how": pr.How})
					}
					continue
				}
				if _, lines, err := fix.SaveLyricWithOptions(rec, pr.Text, false, lyricOpt); err == nil {
					lrcPath := core.Str(rec["lrc_path"])
					if lrcPath == "" {
						lrcPath = strings.TrimSuffix(core.Str(rec["path"]), filepath.Ext(core.Str(rec["path"]))) + ".lrc"
					}
					rec["lrc_path"] = lrcPath
					rec["lrc_name"] = filepath.Base(lrcPath)
					fresh := RecheckTrack(rec, lrcPath, cfg)
					ApplyLyricReview(fresh, pr)
					pendingDl = append(pendingDl, fresh)
					pendingDlBase = append(pendingDlBase, base)
					pendingGot++
					if hadLrc {
						pendingAxis++
					}
					action := "补歌词"
					actionCode := "auto_lyrics_written"
					if hadLrc {
						action = "补时间轴"
						actionCode = "auto_lyrics_written_axis"
					}
					j.LogP("info", fmt.Sprintf("%s：%s写入 %d 行（%s，%s）", core.Str(rec["name"]), action, lines, pr.Cand.Source, pr.How),
						actionCode, core.Obj{"name": core.Str(rec["name"]), "lines": lines, "source": pr.Cand.Source, "how": pr.How})
				} else {
					downloadFailed++
					j.LogP("warn", fmt.Sprintf("%s：%s", core.Str(rec["name"]), err.Error()),
						"auto_lyrics_item_warn", core.Obj{"name": core.Str(rec["name"]), "detail": err.Error()})
				}
			}
			flushDl()
			if j.Cancelled() {
				setAutoCancelled()
				return
			}
		}

		if doLocalFix {
			j.SetStage("修复", "正在执行本地修复…")
			fixSource := TrackList()
			if dryRun {
				fixSource = source
			}
			if scoped {
				var keep []core.Obj
				for _, t := range fixSource {
					if inScope(t) {
						keep = append(keep, t)
					}
				}
				fixSource = keep
			}
			var fixTargets []string
			for _, t := range fixSource {
				if inScope(t) && hasLocalActions(t, cfg) {
					fixTargets = append(fixTargets, core.Str(t["id"]))
				}
			}
			pendingFix := []core.Obj{}
			pendingFixBase := []core.Obj{}
			flushFix := func() {
				if len(pendingFix) == 0 {
					return
				}
				nextScopeIDs := RenamedScopeIDs(trackIDs, pendingFix)
				if err := SaveTrackBatch(pendingFix, pendingFixBase); err != nil {
					saveFailed += len(pendingFix)
					j.LogP("error", fmt.Sprintf("自动修复：%d 首曲库保存失败：%s", len(pendingFix), err.Error()),
						"auto_fix_save_failed", core.Obj{"n": len(pendingFix), "detail": err.Error()})
				} else {
					fixed += len(pendingFix)
					trackIDs = nextScopeIDs
				}
				pendingFix = nil
				pendingFixBase = nil
			}
			for i, id := range fixTargets {
				if j.Cancelled() {
					flushFix()
					setAutoCancelled()
					return
				}
				rec := getRec(id)
				if rec == nil {
					continue
				}
				base := CopyObj(rec)
				j.Tick(60+i*10/core.MaxInt(1, len(fixTargets)), core.Str(rec["name"]))
				var issueForAction = func(a string) core.Obj {
					for _, is := range scan.IssueList(rec) {
						if core.Str(is["fix"]) == a {
							return is
						}
					}
					return core.Obj{}
				}
				acts := []string{}
				for _, is := range scan.IssueList(rec) {
					fix := core.Str(is["fix"])
					if fix == "" || fix == "download_lyric" {
						continue
					}
					if b, _ := is["manual"].(bool); b {
						continue
					}
					// 整理落位的文件，路径是按标签算出来的：标签可以改，但文件名不能
					// 由自动流程改——自动改名只动文件名不动目录，会让目录和文件名的
					// 口径分裂。
					if (ownedErr != nil || pathOwned(ownedPaths, rec)) && fix == "rename_audio" {
						continue
					}
					if fix == "rename_audio" {
						if on, _ := cfg["rename_audio_with_lrc"].(bool); !on {
							continue
						}
					}
					if fix == "fix_tags" && !doTagFix {
						continue
					}
					// 简繁只按用户选择执行；中英选“标准”时不整理。
					if fix == "to_simplified" && lyricOpt.Zh != "t2s" {
						continue
					}
					if fix == "to_traditional" && lyricOpt.Zh != "s2t" {
						continue
					}
					if fix == "merge_bilingual" && lyricOpt.Bi == "std" {
						continue
					}
					if !contains(acts, fix) {
						acts = append(acts, fix)
					}
				}
				details := []string{}
				for _, a := range acts {
					if _, ok := fix.ActionLabels[a]; !ok {
						continue
					}
					msg, err := fix.RunActionWithOptions(rec, a, issueForAction(a), dryRun, lyricOpt)
					if err != nil {
						// 「本来就是目标状态」不是问题：与全自动路径（ErrNoChange 不计
						// applied 也不刷 warn）保持一致，避免日志噪音看着像出错。
						if errors.Is(err, fix.ErrNoChange) {
							continue
						}
						j.LogP("warn", fmt.Sprintf("%s · %s：%s", core.Str(rec["name"]), fix.ActionLabels[a], err.Error()),
							"auto_fix_item_warn", core.Obj{"name": core.Str(rec["name"]), "action": fix.ActionLabels[a], "action_code": a, "detail": err.Error()})
						continue
					}
					details = append(details, msg)
				}
				if len(details) > 0 {
					j.LogP("info", core.Str(rec["name"])+"："+strings.Join(details, "；"),
						"auto_fix_item_done", core.Obj{"name": core.Str(rec["name"]), "details": strings.Join(details, "；")})
					if !dryRun {
						fresh := RecheckTrack(rec, core.Str(rec["lrc_path"]), cfg)
						fix.ApplyManual(fresh, fix.ManualOf(rec), nil)
						pendingFix = append(pendingFix, fresh)
						pendingFixBase = append(pendingFixBase, base)
					} else {
						fixed++
					}
				}
			}
			flushFix()
			if j.Cancelled() {
				setAutoCancelled()
				return
			}
			if !dryRun {
				// 修复阶段可能改名/换路径；后续阶段和最终统计都必须使用新 ID。
				refreshSource()
				fixSource = TrackList()
				if scoped {
					var keep []core.Obj
					for _, t := range fixSource {
						if inScope(t) {
							keep = append(keep, t)
						}
					}
					fixSource = keep
				}
			}

			// 终处理：范围内已有歌词统一执行简繁 / 中英模式 / 抬头补齐。
			j.SetStage("统一格式", "正在统一简繁、双语与歌词抬头…")
			pendingFmt := []core.Obj{}
			pendingFmtBase := []core.Obj{}
			flushFmt := func() {
				if len(pendingFmt) == 0 {
					return
				}
				if err := SaveTrackBatch(pendingFmt, pendingFmtBase); err != nil {
					saveFailed += len(pendingFmt)
					j.LogP("error", fmt.Sprintf("格式统一：%d 首曲库保存失败：%s", len(pendingFmt), err.Error()),
						"format_save_failed", core.Obj{"n": len(pendingFmt), "detail": err.Error()})
				} else {
					formatted += len(pendingFmt)
				}
				pendingFmt = nil
				pendingFmtBase = nil
			}
			for i, t := range fixSource {
				if j.Cancelled() {
					flushFmt()
					setAutoCancelled()
					return
				}
				rec := getRec(core.Str(t["id"]))
				if rec == nil || core.Str(rec["lrc_path"]) == "" || fix.LyricLocked(rec) {
					continue
				}
				if b, _ := rec["instrumental"].(bool); b {
					continue
				}
				base := CopyObj(rec)
				j.Tick(70+i*10/core.MaxInt(1, len(fixSource)), core.Str(rec["name"]))
				changed, err := FinalizeLocalLyric(rec, lyricOpt, dryRun)
				if err != nil {
					j.LogP("warn", core.Str(rec["name"])+" · 统一格式："+err.Error(),
						"format_item_error", core.Obj{"name": core.Str(rec["name"]), "detail": err.Error()})
					continue
				}
				if changed {
					suffix := ""
					if dryRun {
						suffix = "（预检）"
					}
					doneCode := "format_item_done"
					if dryRun {
						doneCode = "format_item_precheck"
					}
					j.LogP("info", core.Str(rec["name"])+"：已按简繁/中英/抬头设置统一"+suffix,
						doneCode, core.Obj{"name": core.Str(rec["name"])})
					if !dryRun {
						fresh := RecheckTrack(rec, core.Str(rec["lrc_path"]), cfg)
						fix.ApplyManual(fresh, fix.ManualOf(rec), nil)
						pendingFmt = append(pendingFmt, fresh)
						pendingFmtBase = append(pendingFmtBase, base)
					} else {
						formatted++
					}
				}
			}
			flushFmt()
			if j.Cancelled() {
				setAutoCancelled()
				return
			}
		}

		if doTagFix {
			j.SetStage("标签", "正在刮削专辑标签与封面…")
			var tagSaveFailed int
			var tagCancelled bool
			var tagSource []core.Obj
			if dryRun {
				tagSource = source
			} else {
				tagSource = TrackList()
				if scoped {
					var keep []core.Obj
					for _, t := range tagSource {
						if inScope(t) {
							keep = append(keep, t)
						}
					}
					tagSource = keep
				}
			}
			j.Tick(80, "正在刮削标签与封面…")
			// 全自动的 total 是 100 百分比，标签刮削内部按曲目序号 Tick 会让进度倒退；
			// 这里只展示阶段消息，完成时统一推到 100。
			// 传 j 而不是 nil：nil 会让刮削跳过所有逐曲取消检查，用户点了取消
			// 之后标签、封面和曲库更新还会一路写到整批结束。
			// 标签阶段占 80–100：内部 Tick 必须映射到这段，按曲目序号直接 Tick
			// 会让总进度从 80 倒退，曲目数超过 100 时还会越过 100。
			tagged, covers, tagSaveFailed, tagCancelled = albummeta.ScrapeAudioTagsRange(j, cfg, tagSource, inScope, getRec, dryRun, 80, 100)
			saveFailed += tagSaveFailed
			if tagCancelled || j.Cancelled() {
				setAutoCancelled()
				return
			}
		}

		scopeTracks := 0
		for _, t := range source {
			if inScope(t) {
				scopeTracks++
			}
		}
		scopeLabel := "曲库"
		if scoped {
			if len(trackIDs) > 0 {
				scopeLabel = fmt.Sprintf("选中 %d 首", len(trackIDs))
			} else {
				scopeLabel = fmt.Sprintf("选中 %d 张专辑", len(albumIDs))
			}
		}
		// done_ids 与 scope_ids 分开：scope_ids 是本轮「试过」的全部曲目（下载/写库
		// 失败的也在内，记账要靠它推进重试次数），done_ids 只留任务结束时真的
		// 不再需要处理的曲目，供自动刮削汇报「完成几首」。
		doneIDs := []string{}
		for _, id := range trackIDs {
			rec := getRec(id)
			if rec == nil {
				continue
			}
			if !AutoNeedsAction(rec) {
				doneIDs = append(doneIDs, id)
			}
		}
		j.SetSummary(core.Obj{"tracks": scopeTracks, "downloaded": got, "axis_downloaded": axisGot,
			"planned_download": plannedDownload, "fixed": fixed, "formatted": formatted,
			"instrumental": instrumentalDone, "album_resolved": albumResolved, "album_failed": albumFailed,
			"tagged": tagged, "covers": covers, "save_failed": saveFailed, "download_failed": downloadFailed,
			"stats": snap["stats"], "scope_ids": append([]string(nil), trackIDs...), "done_ids": doneIDs,
			"dry_run": dryRun, "tag_fix": doTagFix,
			"zh": lyricOpt.Zh, "bi": lyricOpt.Bi, "album_match": doAlbumMatch, "scope": scopeLabel})
		msg := fmt.Sprintf("%s Total %d 首，新补歌词 %d 首（其中补时间轴 %d 首），本地修复 %d 首，格式统一 %d 首，标签 %d 首 / 封面 %d 首",
			scopeLabel, scopeTracks, got, axisGot, fixed, formatted, tagged, covers)
		if downloadFailed > 0 {
			msg += fmt.Sprintf("，歌词写入失败 %d 首", downloadFailed)
		}
		if saveFailed > 0 {
			msg += fmt.Sprintf("，曲库保存失败 %d 首", saveFailed)
		}
		if dryRun {
			msg = fmt.Sprintf("%s Total %d 首，预检可补歌词 %d 首，可本地修复 %d 首，可统一格式 %d 首（未写入任何文件）",
				scopeLabel, scopeTracks, plannedDownload, fixed, formatted)
		}
		j.Tick(100, "")
		scopeCode := "library"
		scopeN := 0
		if len(trackIDs) > 0 {
			scopeCode, scopeN = "tracks", len(trackIDs)
		} else if len(albumIDs) > 0 {
			scopeCode, scopeN = "albums", len(albumIDs)
		}
		code := "auto_all_done"
		if dryRun {
			code = "auto_all_done_precheck"
		}
		j.SetStageC("完成", msg, code, core.Obj{
			"scope_code": scopeCode, "scope_n": scopeN, "tracks": scopeTracks,
			"lyrics": got, "axis": axisGot, "fixed": fixed, "formatted": formatted,
			"tags": tagged, "covers": covers, "lyrics_failed": downloadFailed, "save_failed": saveFailed,
			"precheck_lyrics": plannedDownload,
		})
		releaseSlots()
		j.SetStatus("done")
	})
}
