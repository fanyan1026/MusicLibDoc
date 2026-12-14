package jobs

// 修复与下载任务（逐首写标签/抓封面/下载歌词）。
import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/match"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func StartFix(req core.Obj, title string) *Job {
	// 修复槽位：CAS 抢占，抢不到直接返回 nil（调用方按 409 提示）。
	// 槽位归属在 NewJob 暴露指针之前写好，排队期间被取消也能正确释放。
	if !FixJobBusy.CompareAndSwap(false, true) {
		return nil
	}
	// 修复会原地改名/写标签，必须与扫描互斥：否则监听触发的增量扫描会扫到
	// 半写标签或改名中间态，在曲库里留下幽灵记录。抢不到就回滚修复槽。
	if !ScanJobBusy.CompareAndSwap(false, true) {
		FixJobBusy.Store(false)
		return nil
	}
	j := NewJob(core.OrDefault(title, "修复歌词"), "fix")
	j.HoldsFixSlot.Store(true)
	j.Request = core.CloneObj(req)
	ids := parseStringList(req["ids"])
	hadIDs := req["ids"] != nil
	actions := parseStringList(req["actions"])
	forceActions := parseStringList(req["force_actions"])
	lyricOpt := core.LyricOptionsFromReq(req)
	dryRun := true
	if b, ok := req["dry_run"].(bool); ok {
		dryRun = b
	}
	overwrite := false
	if b, _ := req["overwrite"].(bool); b {
		overwrite = true
	}
	force := false
	if b, _ := req["force"].(bool); b {
		force = true
	}
	return Default.Submit(j, func(j *Job) {
		// 槽位释放幂等：正常结束由 defer 释放；排队时被取消走 ReleaseQueuedSlots。
		// 两处都经 j.slotsReleased CAS 保证只放一次，不会清掉下一个修复抢到的槽位。
		var slotReleased atomic.Bool
		releaseSlot := func() {
			if slotReleased.CompareAndSwap(false, true) {
				j.ReleaseQueuedSlots()
			}
		}
		defer releaseSlot()
		targets := ids
		if len(targets) == 0 && !hadIDs && (len(actions) > 0 || len(forceActions) > 0) {
			// 指定动作但没给曲目 ID 时，旧逻辑会把它当成“全库执行”。
			// 重命名音频这类动作一旦全库跑，代价太大且难以撤销，直接拒绝。
			j.SetStageC("失败", "指定修复动作时必须同时提供曲目 ID", "fix_ids_required", nil)
			j.SetSummary(core.Obj{"error": "actions 缺少 ids"})
			j.SetStatus("error")
			return
		}
		if len(targets) == 0 && hadIDs {
			j.SetStageC("失败", "勾选的曲目已经不在曲库，已停止", "fix_selection_missing", nil)
			j.SetSummary(core.Obj{"error": "ids 没有对应曲目"})
			j.SetStatus("error")
			return
		}
		if len(targets) == 0 {
			for _, t := range TrackList() {
				targets = append(targets, core.Str(t["id"]))
			}
		}
		j.SetTotal(len(targets))
		applied := []interface{}{}
		skipped := []interface{}{}
		failed := []interface{}{}
		// 批量保存：逐首 saveTrackChecked 每次都会序列化并原子重写整个
		// tracks.json，几千首时写盘量是 O(N²)。这里先收集 fresh 记录，
		// 在循环末尾用一次 saveTracks 落盘；失败则整批计入 failed。
		pendingFresh := []core.Obj{}
		pendingBase := []core.Obj{}
		pendingApplied := []interface{}{}
		flushPending := func() {
			if len(pendingFresh) == 0 {
				return
			}
			if err := SaveTrackBatch(pendingFresh, pendingBase); err != nil {
				j.LogP("error", fmt.Sprintf("修复结果：%d 首曲库保存失败：%s", len(pendingFresh), err.Error()),
					"fix_save_failed", core.Obj{"n": len(pendingFresh), "detail": err.Error()})
				// 改名动作在写库之前就动了磁盘：不把文件搬回去，曲库会指向一个
				// 已不存在的旧路径，下次扫描按新路径重建记录，人工标记全丢。
				rolled, notRolled := 0, 0
				for i := range pendingBase {
					if i >= len(pendingFresh) {
						break
					}
					if ok := rollbackRenamed(pendingBase[i], pendingFresh[i]); ok {
						rolled++
					} else if core.Str(pendingBase[i]["path"]) != core.Str(pendingFresh[i]["path"]) {
						notRolled++
					}
				}
				if rolled > 0 {
					j.LogP("warn", fmt.Sprintf("曲库保存失败，已把 %d 首改名的文件搬回原位", rolled),
						"fix_rollback_ok", core.Obj{"n": rolled})
				}
				if notRolled > 0 {
					j.LogP("error", fmt.Sprintf("%d 首改名回滚失败，文件可能已不在曲库记录的旧路径上，请手动核对", notRolled),
						"fix_rollback_fail", core.Obj{"n": notRolled})
				}
				for _, item := range pendingApplied {
					row, _ := item.(core.Obj)
					reason := "曲库保存失败"
					reasonCode := "library_save_failed"
					if notRolled > 0 {
						reason += "，改名已尽量回滚（部分失败，见日志）"
						reasonCode = "library_save_failed_rollback"
					}
					failed = append(failed, core.Obj{"id": row["id"], "action": "save", "reason": reason, "reason_code": reasonCode})
				}
			} else {
				applied = append(applied, pendingApplied...)
			}
			pendingFresh = nil
			pendingBase = nil
			pendingApplied = nil
		}
		cancel := func() {
			flushPending()
			j.SetSummary(core.Obj{"applied": applied, "skipped": skipped, "failed": failed,
				"dry_run": dryRun, "cancelled": true})
			j.SetStatus("cancelled")
		}
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		cfg["bi"] = lyricOpt.Bi
		// 修复任务原地写已有文件（覆盖标签、更新 .lrc）：POSIX/Windows ACL
		// 都可能出现「目录不可建新文件但已有文件可写」的场景。
		// 去掉整根预检（blockedRootsForPaths 用 os.CreateTemp 测目录创建权限），
		// 让实际写入失败时由 media.WriteAudioTagsWithCover / store.AtomicWrite
		// 返回真实错误；下面是最后一道保险：即使标签库只返回裸的 permission denied
		// （不是 *os.PathError），也用曲目路径补上「哪个目录、怎么授权」。
		// 整批任务的根不可写保护在任务层已不存在——写盘失败自然停在那一首，其余继续。
		for i, id := range targets {
			if j.Cancelled() {
				cancel()
				return
			}
			rec := TrackByID(id)
			if rec == nil {
				skipped = append(skipped, core.Obj{"id": id, "reason": "曲目不在曲库里", "reason_code": "track_not_in_library"})
				j.Tick(i+1, id)
				continue
			}
			base := CopyObj(rec)
			j.Tick(i+1, core.Str(rec["name"]))
			done := map[string]string{}
			details := []string{}
			acts := []string{}
			// 这首曲目自身真实存在的问题动作。
			own := map[string]bool{}
			for _, is := range scan.IssueList(rec) {
				if f := core.Str(is["fix"]); f != "" {
					own[f] = true
				}
			}
			// 自建请求：只做请求里的、且这首曲目确实存在的问题动作。
			// 多选修复时前端传的是所选曲目的问题码并集，逐首照单全跑会把简繁转换、
			// 补抬头、修标签等动作套到没有该问题的曲目上，产生大量无意义失败。
			if len(actions) > 0 {
				for _, a := range actions {
					if _, ok := fix.ActionLabels[a]; !ok {
						continue
					}
					if !own[a] {
						skipped = append(skipped, core.Obj{"id": id, "action": a, "reason": "曲目没有该问题，未执行", "reason_code": "issue_absent"})
						continue
					}
					acts = append(acts, a)
				}
			} else {
				for _, is := range scan.IssueList(rec) {
					fix := core.Str(is["fix"])
					if fix == "download_lyric" || fix == "replace_lyric" || fix == "" {
						continue
					}
					if b, _ := is["manual"].(bool); b && !force {
						continue
					}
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
			}
			for _, a := range forceActions {
				if !contains(acts, a) {
					acts = append(acts, a)
				}
			}
			// scan.IssueList 返回的是曲库内的共享 map；必须深拷贝后再写入 overwrite，
			// 否则预检也会污染内存曲库，且与其它 goroutine 构成无锁 map 读写。
			var issueForAction = func(a string) core.Obj {
				for _, is := range scan.IssueList(rec) {
					if core.Str(is["fix"]) == a {
						return is
					}
				}
				return core.Obj{}
			}
			for _, a := range acts {
				if done[a] != "" {
					continue
				}
				isReq := core.CloneObj(issueForAction(a))
				if overwrite {
					isReq["overwrite"] = true
				}
				msg, err := fix.RunActionWithOptions(rec, a, isReq, dryRun, lyricOpt)
				if errors.Is(err, fix.ErrNoChange) {
					// 动作检查后确认本来就是目标状态，没有写入任何东西。
					// 必须计入 skipped 而非 applied，否则「已处理 N 首」会虚报。
					j.LogP("info", fmt.Sprintf("%s · %s：无需修改，已跳过", core.Str(rec["name"]), fix.ActionLabels[a]),
						"fix_item_skip", core.Obj{"name": core.Str(rec["name"]), "action": fix.ActionLabels[a], "action_code": a})
					skipped = append(skipped, core.Obj{"id": id, "action": a, "reason": "无需修改", "reason_code": "no_change"})
					done[a] = "skip"
					continue
				}
				if err != nil {
					// 标签/歌词库可能只回裸的 "permission denied"，不带路径；
					// 用曲目路径补上下文（非权限错误会原样返回，不改变文案）。
					err = store.WrapDirWriteError(err, core.Str(rec["path"]))
					if dryRun {
						j.LogP("warn", fmt.Sprintf("%s · %s：%s", core.Str(rec["name"]), fix.ActionLabels[a], err.Error()),
							"fix_item_precheck_warn", core.Obj{"name": core.Str(rec["name"]), "action": fix.ActionLabels[a], "action_code": a, "detail": err.Error()})
						skipped = append(skipped, core.Obj{"id": id, "action": a, "reason": err.Error(), "reason_params": core.DetailParams(err)})
					} else {
						j.LogP("error", fmt.Sprintf("%s · %s：%s", core.Str(rec["name"]), fix.ActionLabels[a], err.Error()),
							"fix_item_error", core.Obj{"name": core.Str(rec["name"]), "action": fix.ActionLabels[a], "action_code": a, "detail": err.Error()})
						failed = append(failed, core.Obj{"id": id, "action": a, "reason": err.Error(), "reason_params": core.DetailParams(err)})
					}
					done[a] = "fail"
					continue
				}
				done[a] = "ok"
				details = append(details, msg)
			}
			if len(details) > 0 {
				j.LogP("info", core.Str(rec["name"])+"："+strings.Join(details, "；"),
					"fix_item_done", core.Obj{"name": core.Str(rec["name"]), "details": strings.Join(details, "；")})
				row := core.Obj{"id": id, "name": core.Str(rec["name"]), "details": strings.Join(details, "；")}
				if dryRun {
					applied = append(applied, row)
				} else {
					fresh := RecheckTrack(rec, core.Str(rec["lrc_path"]), cfg)
					fix.ApplyManual(fresh, fix.ManualOf(rec), nil)
					pendingFresh = append(pendingFresh, fresh)
					pendingBase = append(pendingBase, base)
					pendingApplied = append(pendingApplied, row)
				}
			}
		}
		flushPending()
		j.SetSummary(core.Obj{"applied": applied, "skipped": skipped, "failed": failed, "dry_run": dryRun})
		msg := fmt.Sprintf("已处理 %d 首", len(applied))
		if len(failed) > 0 {
			msg += fmt.Sprintf("，失败 %d", len(failed))
		}
		if len(skipped) > 0 {
			msg += fmt.Sprintf("，跳过 %d", len(skipped))
		}
		if dryRun {
			msg += "（仅预检，未写入）"
		}
		code := "fix_done"
		if dryRun {
			code = "fix_precheck_done"
		}
		j.SetStageC("完成", msg, code, core.Obj{
			"applied": len(applied), "failed": len(failed), "skipped": len(skipped), "dry_run": dryRun,
		})
		j.SetStatus("done")
	})
}

// ---------------- 下载任务 ----------------

func StartDownload(req core.Obj, title string) *Job {
	// 下载槽位：同一时刻只允许一个 download 任务，已有任务在跑时返回 nil，
	// 调用方据此提示「已有下载任务在进行」。其他类型任务不受影响。
	if !DownloadJobBusy.CompareAndSwap(false, true) {
		return nil
	}
	// 下载同样写盘（写 .lrc、写标签），与扫描互斥；抢不到回滚下载槽。
	if !ScanJobBusy.CompareAndSwap(false, true) {
		DownloadJobBusy.Store(false)
		return nil
	}
	j := NewJob(core.OrDefault(title, "匹配歌词"), "download")
	j.Request = core.CloneObj(req)
	albumIDs := parseStringList(req["album_ids"])
	ids := parseStringList(req["ids"])
	hadIDs := req["ids"] != nil
	dryRun := false
	if b, ok := req["dry_run"].(bool); ok {
		dryRun = b
	}
	// mode: missing（只补缺，默认）/ selected（缺的补，已有只覆盖 overwrite_ids）/
	// all（整张重下，仍默认保护 perfect/manual）。legacy overwrite=true 等价 all。
	mode := core.OrDefault(core.Str(req["mode"]), "missing")
	if b, _ := req["overwrite"].(bool); b {
		mode = "all"
	}
	if mode != "missing" && mode != "selected" && mode != "all" {
		mode = "missing"
	}
	overwriteIDs := parseStringList(req["overwrite_ids"])
	forceManual, _ := req["force_manual"].(bool)
	lyricOpt := core.LyricOptionsFromReq(req)
	return Default.Submit(j, func(j *Job) {
		// 与扫描槽位同理：排队任务被取消时 RequestCancel 会释放一次，
		// 这里用幂等释放，避免重复清理把后来任务刚抢到的槽位清掉。
		var slotReleased atomic.Bool
		releaseSlot := func() {
			if slotReleased.CompareAndSwap(false, true) {
				j.ReleaseQueuedSlots()
			}
		}
		defer releaseSlot()
		targets := ids
		scopeByAlbum := len(albumIDs) > 0
		if scopeByAlbum {
			targets = append([]string{}, idsInAlbums(albumIDs)...)
			if len(targets) == 0 {
				// 显式给了专辑却找不到曲目，必须报错；绝不能回退成全库缺歌词。
				j.SetStageC("失败", "选中的专辑没有曲目，已停止，不会回退全库", "selection_album_empty", nil)
				j.SetSummary(core.Obj{"error": "album_ids 没有对应曲目", "album_ids": albumIDs})
				j.SetStatus("error")
				return
			}
		}
		if len(targets) == 0 && hadIDs {
			j.SetStageC("失败", "勾选的曲目已经不在曲库，已停止，不会回退全库", "selection_tracks_missing", nil)
			j.SetSummary(core.Obj{"error": "ids 没有对应曲目"})
			j.SetStatus("error")
			return
		}
		if len(targets) == 0 {
			// 只有完全没给范围（既没有 album_ids 也没有 ids）时才允许全库缺歌词。
			for _, t := range TrackList() {
				if core.Str(t["lrc_path"]) == "" {
					targets = append(targets, core.Str(t["id"]))
				}
			}
		}
		j.SetTotal(len(targets))
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		cfg["bi"] = lyricOpt.Bi
		var downloaded, skipped, failed []interface{}
		// 下载循环同样把逐首写库改成末尾一次批量写；取消时先落盘再退出，
		// 避免已经写入的歌词文件在曲库里没有登记。
		pendingFresh := []core.Obj{}
		pendingBase := []core.Obj{}
		pendingDownloaded := []interface{}{}
		flushPending := func() {
			if len(pendingFresh) == 0 {
				return
			}
			if err := SaveTrackBatch(pendingFresh, pendingBase); err != nil {
				j.LogP("error", fmt.Sprintf("下载结果：%d 首曲库保存失败：%s", len(pendingFresh), err.Error()),
					"lyrics_save_failed", core.Obj{"n": len(pendingFresh), "detail": err.Error()})
				for _, item := range pendingDownloaded {
					row, _ := item.(core.Obj)
					failed = append(failed, core.Obj{"id": row["id"], "reason": "歌词已写入，但曲库保存失败", "reason_code": "lyrics_saved_index_failed"})
				}
			} else {
				downloaded = append(downloaded, pendingDownloaded...)
			}
			pendingFresh = nil
			pendingBase = nil
			pendingDownloaded = nil
		}
		cancel := func() {
			flushPending()
			j.SetSummary(core.Obj{"downloaded": downloaded, "skipped": skipped, "failed": failed,
				"dry_run": dryRun, "mode": mode, "cancelled": true})
			j.SetStatus("cancelled")
		}
		for i, id := range targets {
			if j.Cancelled() {
				cancel()
				return
			}
			rec := TrackByID(id)
			if rec == nil {
				skipped = append(skipped, core.Obj{"id": id, "reason": "曲目不在曲库里", "reason_code": "track_not_in_library"})
				j.Tick(i+1, id)
				continue
			}
			base := CopyObj(rec)
			j.Tick(i+1, core.Str(rec["name"]))
			if b, _ := rec["instrumental"].(bool); b {
				skipped = append(skipped, core.Obj{"id": id, "reason": "纯音乐", "reason_code": "instrumental_skip"})
				continue
			}
			// 已有歌词默认一律保留：删除 app 数据重扫后，旧曲目记录会丢，
			// 但 .lrc 还在；即使平台专辑已映射到具体 song_id，也不能因此
			// 把用户已经修过的歌词再整批覆盖。
			if core.Str(rec["lrc_path"]) != "" {
				if mode == "missing" {
					skipped = append(skipped, core.Obj{"id": id, "reason": "已有歌词", "reason_code": "lyrics_exists"})
					continue
				}
				if mode == "selected" && !contains(overwriteIDs, id) {
					skipped = append(skipped, core.Obj{"id": id, "reason": "已有歌词，未勾选覆盖", "reason_code": "lyrics_exists_no_overwrite"})
					continue
				}
				if fix.LyricLocked(rec) && !forceManual {
					skipped = append(skipped, core.Obj{"id": id, "reason": "已人工确认或标记，默认保留", "reason_code": "lyrics_manual_keep"})
					continue
				}
			}
			pr := match.ChooseForTrack(rec, cfg, j.Logf)
			if pr != nil && pr.Err != nil {
				failed = append(failed, core.Obj{"id": id, "reason": "平台取词失败（网络/风控），可重试：" + pr.Err.Error(),
					"reason_code": "platform_lyrics_failed", "reason_params": core.DetailParams(pr.Err)})
				j.LogP("warn", core.Str(rec["name"])+"：平台取词失败，可重试："+pr.Err.Error(),
					"lyrics_platform_failed", core.Obj{"name": core.Str(rec["name"]), "detail": pr.Err.Error()})
				continue
			}
			if pr == nil || pr.Text == "" {
				skipped = append(skipped, core.Obj{"id": id, "reason": "没有匹配够好的候选", "reason_code": "no_good_candidate"})
				j.LogP("info", core.Str(rec["name"])+"：没有匹配够好的候选",
					"lyrics_no_candidate", core.Obj{"name": core.Str(rec["name"])})
				continue
			}
			path, lines, err := fix.SaveLyricWithOptions(rec, pr.Text, dryRun, lyricOpt)
			if err != nil {
				failed = append(failed, core.Obj{"id": id, "reason": err.Error(), "reason_params": core.DetailParams(err)})
				j.LogP("error", core.Str(rec["name"])+"："+err.Error(),
					"lyrics_write_failed", core.Obj{"name": core.Str(rec["name"]), "detail": err.Error()})
				continue
			}
			// 摘要里只放 id/名字/来源/行数/评分：歌词正文动辄几十 KB，
			// 塞进 summary 会被 /api/jobs 每秒轮询放大到几十~几百 MB，
			// 并且随曲目数线性占内存（快照还保留最近 60 个完成的任务）。
			row := core.Obj{"id": id, "name": core.Str(rec["name"]), "source": pr.Cand.Source,
				"score": pr.Score, "lines": lines, "path": path}
			if !dryRun {
				rec["lrc_path"] = path
				rec["lrc_name"] = filepath.Base(path)
				fresh := RecheckTrack(rec, path, cfg)
				ApplyLyricReview(fresh, pr)
				pendingFresh = append(pendingFresh, fresh)
				pendingBase = append(pendingBase, base)
				pendingDownloaded = append(pendingDownloaded, row)
			} else {
				downloaded = append(downloaded, row)
			}
			j.LogP("info", fmt.Sprintf("%s：%s 写入 %d 行（评分 %.0f，%s）", core.Str(rec["name"]), pr.Cand.Source, lines, pr.Score, pr.How),
				"lyrics_written", core.Obj{"name": core.Str(rec["name"]), "source": pr.Cand.Source, "lines": lines, "score": pr.Score, "how": pr.How})
		}
		flushPending()
		j.SetSummary(core.Obj{"downloaded": downloaded, "skipped": skipped, "failed": failed, "dry_run": dryRun, "mode": mode})
		j.SetStageC("完成", fmt.Sprintf("写入 %d 首，跳过 %d，失败 %d", len(downloaded), len(skipped), len(failed)), "lyrics_download_done", core.Obj{"n": len(downloaded), "skipped": len(skipped), "failed": len(failed)})
		j.SetStatus("done")
	})
}
