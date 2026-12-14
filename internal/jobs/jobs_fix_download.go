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

// fixRun 是一次批量修复的全部状态。逐首处理时只关心，当前曲目、已累积的
// applied/skipped/failed 以及待落盘的 pending 批次，挂在结构上避免闭包里
// 十几个共享变量互相影响。
type fixRun struct {
	j      *Job
	ids    []string
	hadIDs bool

	actions      []string
	forceActions []string
	lyricOpt     core.LyricWriteOptions
	dryRun       bool
	overwrite    bool
	force        bool

	cfg     core.Obj
	targets []string

	applied, skipped, failed []interface{}
	// 批量保存：逐首 saveTrackChecked 每次都会序列化并原子重写整个
	// tracks.json，几千首时写盘量是 O(N²)。这里先收集 fresh 记录，
	// 在循环末尾用一次 saveTracks 落盘；失败则整批计入 failed。
	pendingFresh   []core.Obj
	pendingBase    []core.Obj
	pendingApplied []interface{}
}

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
	dryRun := true
	if b, ok := req["dry_run"].(bool); ok {
		dryRun = b
	}
	r := &fixRun{
		j:            j,
		ids:          parseStringList(req["ids"]),
		hadIDs:       req["ids"] != nil,
		actions:      parseStringList(req["actions"]),
		forceActions: parseStringList(req["force_actions"]),
		lyricOpt:     core.LyricOptionsFromReq(req),
		dryRun:       dryRun,
		overwrite:    boolOf(req["overwrite"]),
		force:        boolOf(req["force"]),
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
		if !r.prepare() {
			return
		}
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		cfg["bi"] = r.lyricOpt.Bi
		r.cfg = cfg
		r.run()
		r.finish()
	})
}

// boolOf 读一个可选的布尔请求字段。
func boolOf(v interface{}) bool {
	b, _ := v.(bool)
	return b
}

// prepare 解析本次要处理的曲目集合；返回 false 表示已写失败状态、应直接结束。
func (r *fixRun) prepare() bool {
	r.targets = r.ids
	if len(r.targets) == 0 && !r.hadIDs && (len(r.actions) > 0 || len(r.forceActions) > 0) {
		// 指定动作但没给曲目 ID 时，旧逻辑会把它当成“全库执行”。
		// 重命名音频这类动作一旦全库跑，代价太大且难以撤销，直接拒绝。
		r.j.SetStageC("失败", "指定修复动作时必须同时提供曲目 ID", "fix_ids_required", nil)
		r.j.SetSummary(core.Obj{"error": "actions 缺少 ids"})
		r.j.SetStatus("error")
		return false
	}
	if len(r.targets) == 0 && r.hadIDs {
		r.j.SetStageC("失败", "勾选的曲目已经不在曲库，已停止", "fix_selection_missing", nil)
		r.j.SetSummary(core.Obj{"error": "ids 没有对应曲目"})
		r.j.SetStatus("error")
		return false
	}
	if len(r.targets) == 0 {
		for _, t := range TrackList() {
			r.targets = append(r.targets, core.Str(t["id"]))
		}
	}
	r.j.SetTotal(len(r.targets))
	return true
}

// flushPending 把这一批修复结果一次落盘。
func (r *fixRun) flushPending() {
	if len(r.pendingFresh) == 0 {
		return
	}
	if err := SaveTrackBatch(r.pendingFresh, r.pendingBase); err != nil {
		r.reportSaveFailure(err)
	} else {
		r.applied = append(r.applied, r.pendingApplied...)
	}
	r.pendingFresh = nil
	r.pendingBase = nil
	r.pendingApplied = nil
}

// reportSaveFailure 处理整批保存失败：尽量回滚改名，并把这批全计入 failed。
func (r *fixRun) reportSaveFailure(err error) {
	r.j.LogP("error", fmt.Sprintf("修复结果：%d 首曲库保存失败：%s", len(r.pendingFresh), err.Error()),
		"fix_save_failed", core.Obj{"n": len(r.pendingFresh), "detail": err.Error()})
	// 改名动作在写库之前就动了磁盘：不把文件搬回去，曲库会指向一个
	// 已不存在的旧路径，下次扫描按新路径重建记录，人工标记全丢。
	rolled, notRolled := r.rollbackRenamed()
	if rolled > 0 {
		r.j.LogP("warn", fmt.Sprintf("曲库保存失败，已把 %d 首改名的文件搬回原位", rolled),
			"fix_rollback_ok", core.Obj{"n": rolled})
	}
	if notRolled > 0 {
		r.j.LogP("error", fmt.Sprintf("%d 首改名回滚失败，文件可能已不在曲库记录的旧路径上，请手动核对", notRolled),
			"fix_rollback_fail", core.Obj{"n": notRolled})
	}
	for _, item := range r.pendingApplied {
		row, _ := item.(core.Obj)
		reason := "曲库保存失败"
		reasonCode := "library_save_failed"
		if notRolled > 0 {
			reason += "，改名已尽量回滚（部分失败，见日志）"
			reasonCode = "library_save_failed_rollback"
		}
		r.failed = append(r.failed, core.Obj{"id": row["id"], "action": "save", "reason": reason, "reason_code": reasonCode})
	}
}

// rollbackRenamed 把本批改名的文件搬回旧路径，返回成功/失败条数。
func (r *fixRun) rollbackRenamed() (rolled, notRolled int) {
	for i := range r.pendingBase {
		if i >= len(r.pendingFresh) {
			break
		}
		if ok := rollbackRenamed(r.pendingBase[i], r.pendingFresh[i]); ok {
			rolled++
		} else if core.Str(r.pendingBase[i]["path"]) != core.Str(r.pendingFresh[i]["path"]) {
			notRolled++
		}
	}
	return rolled, notRolled
}

// cancel 取消时也要先落盘，避免已写入的标签/改名没有登记进曲库。
func (r *fixRun) cancel() {
	r.flushPending()
	r.j.SetSummary(core.Obj{"applied": r.applied, "skipped": r.skipped, "failed": r.failed,
		"dry_run": r.dryRun, "cancelled": true})
	r.j.SetStatus("cancelled")
}

// run 逐首处理。修复任务原地写已有文件（覆盖标签、更新 .lrc）：POSIX/Windows
// ACL 都可能出现「目录不可建新文件但已有文件可写」的场景，所以删除了整根
// 预检，写盘失败自然停在那一首，其余继续。
func (r *fixRun) run() {
	for i, id := range r.targets {
		if r.j.Cancelled() {
			r.cancel()
			return
		}
		r.runItem(i, id)
	}
}

// runItem 处理一首曲目：选动作、逐个执行、合格的写进待落盘批次。
func (r *fixRun) runItem(i int, id string) {
	rec := TrackByID(id)
	if rec == nil {
		r.skipped = append(r.skipped, core.Obj{"id": id, "reason": "曲目不在曲库里", "reason_code": "track_not_in_library"})
		r.j.Tick(i+1, id)
		return
	}
	base := CopyObj(rec)
	r.j.Tick(i+1, core.Str(rec["name"]))
	details := r.applyActions(rec, id)
	if len(details) == 0 {
		return
	}
	r.j.LogP("info", core.Str(rec["name"])+"："+strings.Join(details, "；"),
		"fix_item_done", core.Obj{"name": core.Str(rec["name"]), "details": strings.Join(details, "；")})
	row := core.Obj{"id": id, "name": core.Str(rec["name"]), "details": strings.Join(details, "；")}
	r.commitItem(rec, base, row)
}

// applyActions 执行这首曲目要跑的全部动作，返回成功动作的说明文字。
func (r *fixRun) applyActions(rec core.Obj, id string) []string {
	acts := r.chooseActions(rec, id)
	for _, a := range r.forceActions {
		if !contains(acts, a) {
			acts = append(acts, a)
		}
	}
	done := map[string]string{}
	var details []string
	for _, a := range acts {
		if done[a] != "" {
			continue
		}
		msg, state := r.runOneAction(rec, id, a)
		done[a] = state
		if msg != "" {
			details = append(details, msg)
		}
	}
	return details
}

// chooseActions 决定这首曲目跑哪些动作。
func (r *fixRun) chooseActions(rec core.Obj, id string) []string {
	// 这首曲目自身真实存在的问题动作。
	own := map[string]bool{}
	for _, is := range scan.IssueList(rec) {
		if f := core.Str(is["fix"]); f != "" {
			own[f] = true
		}
	}
	if len(r.actions) > 0 {
		// 自建请求：只做请求里的、且这首曲目确实存在的问题动作。
		// 多选修复时前端传的是所选曲目的问题码并集，逐首照单全跑会把简繁转换、
		// 补抬头、修标签等动作套到没有该问题的曲目上，产生大量无意义失败。
		var acts []string
		for _, a := range r.actions {
			if _, ok := fix.ActionLabels[a]; !ok {
				continue
			}
			if !own[a] {
				r.skipped = append(r.skipped, core.Obj{"id": id, "action": a, "reason": "曲目没有该问题，未执行", "reason_code": "issue_absent"})
				continue
			}
			acts = append(acts, a)
		}
		return acts
	}
	return r.autoActions(rec)
}

// autoActions 从这首曲目的问题清单里推导动作（受 force / 简繁 / 双语选项约束）。
func (r *fixRun) autoActions(rec core.Obj) []string {
	var acts []string
	for _, is := range scan.IssueList(rec) {
		fixCode := core.Str(is["fix"])
		if fixCode == "download_lyric" || fixCode == "replace_lyric" || fixCode == "" {
			continue
		}
		if b, _ := is["manual"].(bool); b && !r.force {
			continue
		}
		if fixCode == "to_simplified" && r.lyricOpt.Zh != "t2s" {
			continue
		}
		if fixCode == "to_traditional" && r.lyricOpt.Zh != "s2t" {
			continue
		}
		if fixCode == "merge_bilingual" && r.lyricOpt.Bi == "std" {
			continue
		}
		if !contains(acts, fixCode) {
			acts = append(acts, fixCode)
		}
	}
	return acts
}

// runOneAction 跑单个动作，返回（说明文字，ok/skip/fail）。失败时按预检/正式
// 分别进 skipped 或 failed。
func (r *fixRun) runOneAction(rec core.Obj, id string, a string) (string, string) {
	isReq := core.CloneObj(issueForAction(rec, a))
	if r.overwrite {
		isReq["overwrite"] = true
	}
	name := core.Str(rec["name"])
	label := fix.ActionLabels[a]
	msg, err := fix.RunActionWithOptions(rec, a, isReq, r.dryRun, r.lyricOpt)
	if errors.Is(err, fix.ErrNoChange) {
		// 动作检查后确认本来就是目标状态，没有写入任何东西。
		// 必须计入 skipped 而非 applied，否则「已处理 N 首」会虚报。
		r.j.LogP("info", fmt.Sprintf("%s · %s：无需修改，已跳过", name, label),
			"fix_item_skip", core.Obj{"name": name, "action": label, "action_code": a})
		r.skipped = append(r.skipped, core.Obj{"id": id, "action": a, "reason": "无需修改", "reason_code": "no_change"})
		return "", "skip"
	}
	if err != nil {
		// 标签/歌词库可能只回裸的 "permission denied"，不带路径；
		// 用曲目路径补上下文（非权限错误会原样返回，不改变文案）。
		err = store.WrapDirWriteError(err, core.Str(rec["path"]))
		if r.dryRun {
			r.j.LogP("warn", fmt.Sprintf("%s · %s：%s", name, label, err.Error()),
				"fix_item_precheck_warn", core.Obj{"name": name, "action": label, "action_code": a, "detail": err.Error()})
			r.skipped = append(r.skipped, core.Obj{"id": id, "action": a, "reason": err.Error(), "reason_params": core.DetailParams(err)})
		} else {
			r.j.LogP("error", fmt.Sprintf("%s · %s：%s", name, label, err.Error()),
				"fix_item_error", core.Obj{"name": name, "action": label, "action_code": a, "detail": err.Error()})
			r.failed = append(r.failed, core.Obj{"id": id, "action": a, "reason": err.Error(), "reason_params": core.DetailParams(err)})
		}
		return "", "fail"
	}
	return msg, "ok"
}

// issueForAction 取触发该动作的问题对象。scan.IssueList 返回的是曲库内的共享
// map，必须深拷贝后再写入 overwrite，否则预检也会污染内存曲库，且与其它
// goroutine 构成无锁 map 读写。
func issueForAction(rec core.Obj, a string) core.Obj {
	for _, is := range scan.IssueList(rec) {
		if core.Str(is["fix"]) == a {
			return is
		}
	}
	return core.Obj{}
}

// commitItem 把本次动作结果并入批次；正式模式还要按新状态复检曲目。
func (r *fixRun) commitItem(rec, base core.Obj, row core.Obj) {
	if r.dryRun {
		r.applied = append(r.applied, row)
		return
	}
	fresh := RecheckTrack(rec, core.Str(rec["lrc_path"]), r.cfg)
	fix.ApplyManual(fresh, fix.ManualOf(rec), nil)
	r.pendingFresh = append(r.pendingFresh, fresh)
	r.pendingBase = append(r.pendingBase, base)
	r.pendingApplied = append(r.pendingApplied, row)
}

// finish 落盘并写任务结论。
func (r *fixRun) finish() {
	r.flushPending()
	r.j.SetSummary(core.Obj{"applied": r.applied, "skipped": r.skipped, "failed": r.failed, "dry_run": r.dryRun})
	msg := fmt.Sprintf("已处理 %d 首", len(r.applied))
	if len(r.failed) > 0 {
		msg += fmt.Sprintf("，失败 %d", len(r.failed))
	}
	if len(r.skipped) > 0 {
		msg += fmt.Sprintf("，跳过 %d", len(r.skipped))
	}
	if r.dryRun {
		msg += "（仅预检，未写入）"
	}
	code := "fix_done"
	if r.dryRun {
		code = "fix_precheck_done"
	}
	r.j.SetStageC("完成", msg, code, core.Obj{
		"applied": len(r.applied), "failed": len(r.failed), "skipped": len(r.skipped), "dry_run": r.dryRun,
	})
	r.j.SetStatus("done")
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
