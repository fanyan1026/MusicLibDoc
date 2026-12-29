package jobs

// 修复与下载任务（逐首写标签/抓封面/下载歌词）。
import (
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/storage"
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

	cfg     map[string]any
	targets []string

	applied         []jobDoneItem
	skipped, failed []jobIssueItem
	// 批量保存：逐首 saveTrackChecked 每次都会序列化并原子重写整个
	// tracks.json，几千首时写盘量是 O(N²)。这里先收集 fresh 记录，
	// 在循环末尾用一次 saveTracks 落盘；失败则整批计入 failed。
	pendingFresh   []model.Track
	pendingBase    []model.Track
	pendingApplied []jobDoneItem
}

func (m *Manager) StartFix(req FixRequest, title string) *Job {
	// 修复槽位：按 token 获取命名 Lease，抢不到直接返回 nil（调用方按 409 提示）。
	// 槽位归属在 NewJob 暴露指针之前绑定，排队期间被取消也能正确释放。
	lease, ok := FixJobBusy.TryAcquire("fix")
	if !ok {
		return nil
	}
	// 修复会原地改名/写标签，必须与扫描互斥：否则监听触发的增量扫描会扫到
	// 半写标签或改名中间态，在曲库里留下幽灵记录。抢不到就回滚修复槽。
	scanLease, scanMeta, ok := reserveScanJobSlot()
	if !ok {
		lease.Release()
		return nil
	}
	j := m.newJobEx(core.OrDefault(title, "修复歌词"), "fix", true, func(j *Job) {
		j.Request = req.rawRequest()
		j.addSlotLease(lease)
		attachScanLease(j, scanLease, scanMeta)
	})
	dryRun := true
	if req.DryRun != nil {
		dryRun = *req.DryRun
	}
	r := &fixRun{
		j:            j,
		ids:          append([]string(nil), req.IDs...),
		hadIDs:       req.HasIDs,
		actions:      append([]string(nil), req.Actions...),
		forceActions: append([]string(nil), req.ForceActions...),
		lyricOpt:     core.LyricOptionsFromFields(req.Zh, req.ZhConvert, req.Bi, req.FillMeta),
		dryRun:       dryRun,
		overwrite:    req.Overwrite,
		force:        req.Force,
	}
	return m.SubmitTask(j, fixRunTask{r: r})
}

// fixRunTask 是修复歌词任务对 jobruntime.Task 的实现：调度器只调用 Run，
// 槽位释放、配置读取与收尾仍保持在任务内，闭包不再是任务族唯一形态。
type fixRunTask struct {
	r *fixRun
}

func (t fixRunTask) Run(j *Job) {
	// 槽位释放幂等：正常结束由 defer 释放；排队时被取消走 ReleaseQueuedSlots。
	// 两处都经 j.slotsReleased CAS 保证只放一次，不会清掉下一个修复抢到的槽位。
	var slotReleased atomic.Bool
	releaseSlot := func() {
		if slotReleased.CompareAndSwap(false, true) {
			j.ReleaseQueuedSlots()
		}
	}
	defer releaseSlot()
	r := t.r
	if !r.prepare() {
		return
	}
	cfg, doneCfg := jobConfig(j)
	defer doneCfg()
	cfg["bi"] = r.lyricOpt.Bi
	r.cfg = cfg
	if !r.run() {
		return
	}
	r.finish()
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
		r.j.SetSummary(model.NoteParams{"error": "actions 缺少 ids"})
		r.j.SetStatus("error")
		return false
	}
	if len(r.targets) == 0 && r.hadIDs {
		r.j.SetStageC("失败", "勾选的曲目已经不在曲库，已停止", "fix_selection_missing", nil)
		r.j.SetSummary(model.NoteParams{"error": "ids 没有对应曲目"})
		r.j.SetStatus("error")
		return false
	}
	if len(r.targets) == 0 {
		r.j.tracks().Each(func(t model.Track) {
			r.targets = append(r.targets, t.ID)
		})
	}
	r.j.SetTotal(len(r.targets))
	return true
}

// flushPending 把这一批修复结果一次落盘。
func (r *fixRun) flushPending() {
	if len(r.pendingFresh) == 0 {
		return
	}
	if err := saveTracks(r.j.tracks(), r.pendingFresh, r.pendingBase); err != nil {
		r.reportSaveFailure(err)
	} else {
		for _, row := range r.pendingApplied {
			r.applied = append(r.applied, row)
			r.j.EmitItem(EventDone, model.NoteParams(row.toParams()))
		}
	}
	r.pendingFresh = nil
	r.pendingBase = nil
	r.pendingApplied = nil
}

// reportSaveFailure 处理整批保存失败：尽量回滚改名，并把这批全计入 failed。
func (r *fixRun) reportSaveFailure(err error) {
	r.j.LogP("error", fmt.Sprintf("修复结果：%d 首曲库保存失败：%s", len(r.pendingFresh), err.Error()),
		"fix_save_failed", model.NoteParams{"n": len(r.pendingFresh), "detail": err.Error()})
	// 改名动作在写库之前就动了磁盘：不把文件搬回去，曲库会指向一个
	// 已不存在的旧路径，下次扫描按新路径重建记录，人工标记全丢。
	rolled, notRolled := r.rollbackRenamed()
	if rolled > 0 {
		r.j.LogP("warn", fmt.Sprintf("曲库保存失败，已把 %d 首改名的文件搬回原位", rolled),
			"fix_rollback_ok", model.NoteParams{"n": rolled})
	}
	if notRolled > 0 {
		r.j.LogP("error", fmt.Sprintf("%d 首改名回滚失败，文件可能已不在曲库记录的旧路径上，请手动核对", notRolled),
			"fix_rollback_fail", model.NoteParams{"n": notRolled})
	}
	for _, row := range r.pendingApplied {
		reason := "曲库保存失败"
		reasonCode := "library_save_failed"
		if notRolled > 0 {
			reason += "，改名已尽量回滚（部分失败，见日志）"
			reasonCode = "library_save_failed_rollback"
		}
		r.fail(jobIssueItem{ID: row.ID, Action: "save", Reason: reason, ReasonCode: reasonCode})
	}
}

// rollbackRenamed 把本批发生路径变更的文件搬回旧路径，返回成功/失败条数。
// 没有改名的记录不计入；歌词路径变更失败同样计入失败，避免只改歌词时漏报。
func (r *fixRun) rollbackRenamed() (rolled, notRolled int) {
	for i := range r.pendingBase {
		if i >= len(r.pendingFresh) {
			break
		}
		base, fresh := r.pendingBase[i], r.pendingFresh[i]
		if !renamePathChanged(base.Path, fresh.Path) && !renamePathChanged(base.LrcPath, fresh.LrcPath) {
			continue
		}
		if rollbackRenamed(base, fresh, r.j.Logf) {
			rolled++
		} else {
			notRolled++
		}
	}
	return rolled, notRolled
}

// cancel 取消时也要先落盘，避免已写入的标签/改名没有登记进曲库；
// 若扫描槽位租约已被回收，旧 worker 不允许再写曲库，只清掉待落盘记录并收尾。
func (r *fixRun) cancel() {
	if r.j.scanSlotLeaseValid() {
		r.flushPending()
	} else {
		r.pendingFresh, r.pendingBase, r.pendingApplied = nil, nil, nil
	}
	r.j.SetSummary(model.NoteParams{"applied": doneParams(r.applied), "skipped": issueParams(r.skipped),
		"failed": issueParams(r.failed), "failed_total": len(r.failed), "failed_ids": issueIDList(r.failed),
		"dry_run": r.dryRun, "cancelled": true})
	r.j.SetStatus("cancelled")
}

// run 逐首处理。修复任务原地写已有文件（覆盖标签、更新 .lrc）：POSIX/Windows
// ACL 都可能出现「目录不可建新文件但已有文件可写」的场景，所以删除了整根
// 预检，写盘失败自然停在那一首，其余继续。
// run 返回 false 表示已走取消收尾，调用方不能再写完成摘要。
func (r *fixRun) run() bool {
	for i, id := range r.targets {
		if r.j.stopRequested() {
			r.cancel()
			return false
		}
		r.runItem(i, id)
	}
	if r.j.stopRequested() {
		r.cancel()
		return false
	}
	return true
}

// runItem 处理一首曲目：选动作、逐个执行、合格的写进待落盘批次。
func (r *fixRun) runItem(i int, id string) {
	track, found := r.j.tracks().GetTrack(id)
	if !found {
		r.skip(jobIssueItem{ID: id, Reason: "曲目不在曲库里", ReasonCode: "track_not_in_library"})
		r.j.Tick(i+1, id)
		return
	}
	base := track.Clone()
	r.j.Tick(i+1, track.Name)
	rec, details := r.applyActions(track, id)
	if len(details) == 0 {
		return
	}
	detailText := strings.Join(details, "；")
	r.j.LogP("info", track.Name+"："+detailText,
		"fix_item_done", model.NoteParams{"name": track.Name, "details": detailText})
	row := jobDoneItem{ID: id, Name: track.Name, Details: detailText}
	r.commitItem(rec, base, row)
}

// applyActions 执行这首曲目要跑的全部动作，返回修改后的记录与成功动作的说明文字。
func (r *fixRun) applyActions(track model.Track, id string) (map[string]any, []string) {
	rec := track.Obj()
	acts := r.chooseActions(track, id)
	for _, a := range r.forceActions {
		if !core.Contains(acts, a) {
			acts = append(acts, a)
		}
	}
	done := map[string]string{}
	var details []string
	for _, a := range acts {
		if done[a] != "" {
			continue
		}
		msg, state := r.runOneAction(track, rec, id, a)
		done[a] = state
		if msg != "" {
			details = append(details, msg)
		}
	}
	return rec, details
}

// chooseActions 决定这首曲目跑哪些动作。
func (r *fixRun) chooseActions(track model.Track, id string) []string {
	// 这首曲目自身真实存在的问题动作。
	own := map[string]bool{}
	for _, is := range track.Issues {
		if is.Fix != "" {
			own[is.Fix] = true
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
				r.skip(jobIssueItem{ID: id, Action: a, Reason: "曲目没有该问题，未执行", ReasonCode: "issue_absent"})
				continue
			}
			acts = append(acts, a)
		}
		return acts
	}
	return r.autoActions(track)
}

// autoActions 从这首曲目的问题清单里推导动作（受 force / 简繁 / 双语选项约束）。
func (r *fixRun) autoActions(track model.Track) []string {
	var acts []string
	for _, is := range track.Issues {
		fixCode := is.Fix
		if fixCode == "download_lyric" || fixCode == "replace_lyric" || fixCode == "" {
			continue
		}
		if b, _ := is.Extra["manual"].(bool); b && !r.force {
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
		if !core.Contains(acts, fixCode) {
			acts = append(acts, fixCode)
		}
	}
	return acts
}

// runOneAction 跑单个动作，返回（说明文字，ok/skip/fail）。失败时按预检/正式
// 分别进 skipped 或 failed。
func (r *fixRun) runOneAction(track model.Track, rec map[string]any, id string, a string) (string, string) {
	isReq := issueForAction(track, a)
	if r.overwrite {
		isReq["overwrite"] = true
	}
	name := track.Name
	label := fix.ActionLabels[a]
	msg, err := fix.RunActionWithOptions(rec, a, isReq, r.dryRun, r.lyricOpt, r.j.Logf)
	if errors.Is(err, fix.ErrNoChange) {
		// 动作检查后确认本来就是目标状态，没有写入任何东西。
		// 必须计入 skipped 而非 applied，否则「已处理 N 首」会虚报。
		r.j.LogP("info", fmt.Sprintf("%s · %s：无需修改，已跳过", name, label),
			"fix_item_skip", model.NoteParams{"name": name, "action": label, "action_code": a})
		r.skip(jobIssueItem{ID: id, Action: a, Reason: "无需修改", ReasonCode: "no_change"})
		return "", "skip"
	}
	if err != nil {
		// 标签/歌词库可能只回裸的 "permission denied"，不带路径；
		// 用曲目路径补上下文（非权限错误会原样返回，不改变文案）。
		err = storage.WrapDirWriteError(err, track.Path)
		if r.dryRun {
			r.j.LogP("warn", fmt.Sprintf("%s · %s：%s", name, label, err.Error()),
				"fix_item_precheck_warn", model.NoteParams{"name": name, "action": label, "action_code": a, "detail": err.Error()})
			r.skip(jobIssueItem{ID: id, Action: a, Reason: err.Error(), ReasonParams: core.DetailParams(err)})
		} else {
			r.j.LogP("error", fmt.Sprintf("%s · %s：%s", name, label, err.Error()),
				"fix_item_error", model.NoteParams{"name": name, "action": label, "action_code": a, "detail": err.Error()})
			r.fail(jobIssueItem{ID: id, Action: a, Reason: err.Error(), ReasonParams: core.DetailParams(err)})
		}
		return "", "fail"
	}
	return msg, "ok"
}

// issueForAction 取触发该动作的问题对象副本。返回新建的顶层 map，写入
// overwrite 不会污染内存曲库的共享 issue 记录。
func issueForAction(track model.Track, a string) model.NoteParams {
	for _, is := range track.Issues {
		if is.Fix == a {
			return model.NoteParams(is.Obj())
		}
	}
	return model.NoteParams{}
}

// commitItem 把本次动作结果并入批次；正式模式还要按新状态复检曲目。
func (r *fixRun) commitItem(rec map[string]any, base model.Track, row jobDoneItem) {
	if r.dryRun {
		r.applied = append(r.applied, row)
		// 预检没有落盘批次，事件必须当场发；正式模式在 flushPending 成功后才发，
		// 保证事件与「写进曲库」一一对应。
		r.j.EmitItem(EventDone, model.NoteParams(row.toParams()))
		return
	}
	fresh := RecheckTrack(model.TrackFromObj(rec), core.Str(rec["lrc_path"]), lyricConfigFromLegacy(r.cfg)).Obj()
	fix.ApplyManual(fresh, fix.ManualOf(rec), nil)
	r.pendingFresh = append(r.pendingFresh, model.TrackFromObj(fresh))
	r.pendingBase = append(r.pendingBase, base)
	r.pendingApplied = append(r.pendingApplied, row)
}

// skip / fail 把逐项结果同时记进 summary 与事件流：两处必须同源，
// 否则任务结束后的事件和 summary 会互相矛盾。
func (r *fixRun) skip(row jobIssueItem) {
	r.skipped = append(r.skipped, row)
	r.j.EmitItem(EventSkipped, model.NoteParams(row.toParams()))
}

func (r *fixRun) fail(row jobIssueItem) {
	r.failed = append(r.failed, row)
	r.j.EmitItem(EventFailed, model.NoteParams(row.toParams()))
}

// finish 落盘并写任务结论。
func (r *fixRun) finish() {
	// 取消请求可能刚好落在 run() 末尾检查之后、finish() 开始之前：补走一次
	// cancel 收尾，不能让任务停在 running 且没有 cancelled 摘要。
	if r.j.stopRequested() {
		if r.j.GetStatus() != "cancelled" {
			r.cancel()
		}
		return
	}
	if r.j.GetStatus() == "cancelled" {
		return
	}
	r.flushPending()
	r.j.SetSummary(model.NoteParams{"applied": doneParams(r.applied), "skipped": issueParams(r.skipped),
		"failed": issueParams(r.failed), "failed_total": len(r.failed), "failed_ids": issueIDList(r.failed),
		"dry_run": r.dryRun})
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
	r.j.SetStageC("完成", msg, code, model.NoteParams{
		"applied": len(r.applied), "failed": len(r.failed), "skipped": len(r.skipped), "dry_run": r.dryRun,
	})
	r.j.SetStatus("done")
}
