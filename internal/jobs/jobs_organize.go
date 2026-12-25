package jobs

// 整理入库任务：规划 → 逐个落位 → 记账。
//
// 与扫描/全自动共用 ScanJobBusy：整理期间 watcher 的增量扫描抢不到槽位，
// 不会把「目录刚建、文件刚复制一半」的中间态扫进库；整理结束释放槽位后，
// watcher 的防抖重试自然会把落位目录扫进来，交给后面的刮削。

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync/atomic"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/storage"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// organizeExecuteLimit 一次任务最多落位多少首（与预览上限一致）。
const organizeExecuteLimit = 500

// organizeLedgerBatch 是入库账本的批量提交条数：逐首 Add 会把整份 intake.json
// 重写 N 遍；每 20 首落盘一次，避免大库整理产生 O(N²) 写放大。
// 落位前已把单条记录写入轻量预写日志（intake.json.pending），批量提交或丢弃后
// 再清理；因此崩溃最多让当前这一小批恢复为「待核对」，不再丢失撤销记录。
const organizeLedgerBatch = 20

// pendingIntake 是一条已落位、等待批量记账的文件。
type pendingIntake struct {
	it    organize.Item
	entry intake.Entry
	out   organize.Outcome
}

type organizeDetail struct {
	Src    string `json:"src"`
	Dst    string `json:"dst"`
	Status string `json:"status"`
	Note   string `json:"note"`
}

// organizeRun 是一次整理入库的执行状态：配置快照、目录地址、账本与累计结果。
type organizeRun struct {
	j            *Job
	deleteSource bool
	override     map[string]any

	cfg   map[string]any
	root  string
	inbox string

	items     []organize.Item
	sum       organize.Summary
	details   []organizeDetail
	processed int
	truncated int
	// ledgerFailed 是「文件已落位，但入库账本写盘或作废旧记录失败」的条数。这些文件
	// 不能继续按普通 placed + done 汇报，否则重启后撤销记录和整理保护会丢失。
	ledgerFailed int
	ledgerRef    *intake.Ledger
	pending      []pendingIntake
	cancelled    bool
}

// StartOrganize 启动一次整理入库。override 是调用方带来的整理配置快照
// （用户改了表单但没点保存），为空则用已保存配置。返回 nil 表示已有重任务在跑。
func (m *Manager) StartOrganize(deleteSource bool, title string, override json.RawMessage) *Job {
	if !ScanJobBusy.CompareAndSwap(false, true) {
		return nil
	}
	j := m.NewJob(core.OrDefault(title, "整理入库"), "organize")
	j.HoldsScanSlot.Store(true)
	j.claimScanSlotLease()
	r := &organizeRun{j: j, deleteSource: deleteSource, override: decodeRawObject(override)}
	return m.Submit(j, func(j *Job) {
		var slotReleased atomic.Bool
		releaseSlot := func() {
			if slotReleased.CompareAndSwap(false, true) {
				j.ReleaseQueuedSlots()
			}
		}
		defer releaseSlot()
		r.execute()
	})
}

// execute 预检 → 收集 → 取账本 → 逐项落位。
func (r *organizeRun) execute() {
	cfg, doneCfg := jobConfig(r.j)
	defer doneCfg()
	r.cfg = r.applyOverride(cfg)
	if !r.precheck() {
		return
	}
	if !r.collect() {
		return
	}
	led := r.ledger()
	if led == nil {
		return
	}
	r.runItems(led)
}

// applyOverride 把调用方带来的整理配置叠到已保存配置上。
// 复制一份再合并：cfg 里的嵌套对象与全局配置共享，直接改会污染下一次读配置。
func (r *organizeRun) applyOverride(cfg map[string]any) map[string]any {
	if len(r.override) == 0 {
		return cfg
	}
	base := model.NoteParams{}
	if cur, ok := cfg["organize"].(map[string]any); ok {
		for k, v := range cur {
			base[k] = v
		}
	}
	cfg["organize"] = store.MergeObj(base, r.override)
	return cfg
}

// abort 写一条可本地化的失败结论；属于「还没搬动任何文件」的预检中止。
func (r *organizeRun) abort(msg, code string, params model.NoteParams) {
	r.j.SetStageC("失败", msg, code, params)
	r.j.SetSummary(model.NoteParams{"error": msg, "placed": 0, "failed": 0})
	r.j.LogP("error", msg, code, params)
	r.j.SetStatus("error")
}

// precheck 搬动任何文件之前只检查「待整理目录可读 + 目标根可写」这一次，
// 失败直接中止并给可执行的授权提示；子目录的写入错误在落位时逐项捕获。
func (r *organizeRun) precheck() bool {
	org := organize.ConfigFrom(r.cfg)
	r.root = org.Root
	r.inbox = org.Inbox
	if r.inbox != "" {
		// deleteSource 时要逐项删源文件，源目录必须可写；否则会跑到落位
		// 阶段才逐项失败，用户看到的是一堆「无法删除源文件」而不是一条预检提示。
		if h := storage.ProbeWithLog(r.inbox, r.deleteSource, func(msg string) { r.j.Logf("WARN", msg) }); !h.OK() {
			detail := h.Message(r.deleteSource)
			r.abort("待整理目录不可读取或不可写入，本次未搬动任何文件："+detail,
				"organize_inbox_inaccessible", model.NoteParams{"dir": r.inbox, "detail": detail})
			return false
		}
	}
	if r.root == "" {
		return true
	}
	// 目标根必须已存在：不自动创建。若存储池未挂载、但 /vol2 之类的父目录
	// 还在，MkdirAll 会把目录建到系统盘上，文件会落到用户找不到的位置。
	if _, statErr := os.Stat(r.root); os.IsNotExist(statErr) {
		r.abort("目标音乐库目录不存在，本次未搬动任何文件。请先在飞牛文件管理里创建该目录（或确认存储池已挂载）后再试："+r.root,
			"organize_root_missing", model.NoteParams{"dir": r.root})
		return false
	} else if h := storage.ProbeWithLog(r.root, true, func(msg string) { r.j.Logf("WARN", msg) }); !h.OK() {
		detail := h.Message(true)
		r.abort("目标音乐库目录不可写入，本次未搬动任何文件："+detail,
			"organize_root_unwritable", model.NoteParams{"dir": r.root, "detail": detail})
		return false
	}
	return true
}

// collect 规划出本次要落位的项；空目录直接完成。
func (r *organizeRun) collect() bool {
	res, err := organize.Collect(organize.ConfigFrom(r.cfg), organizeExecuteLimit)
	if err != nil {
		// 与上面的目录预检一致：把待整理目录结构化带出去，英文界面
		// 不会只剩「读取失败」而不知道是哪个目录。
		params := model.NoteParams{"dir": r.inbox, "detail": err.Error()}
		r.j.SetStageC("失败", err.Error(), "organize_collect_failed", params)
		r.j.SetSummary(model.NoteParams{"error": err.Error()})
		r.j.LogP("error", err.Error(), "organize_collect_failed", params)
		r.j.SetStatus("error")
		return false
	}
	for _, w := range res.Warnings {
		r.j.LogP("warn", w, "organize_warning", model.NoteParams{"detail": w})
	}
	if len(res.Items) == 0 {
		r.j.SetStage("完成", "待整理目录里没有音频文件")
		r.j.SetSummary(model.NoteParams{"total": 0})
		r.j.SetStatus("done")
		return false
	}
	r.items = res.Items
	r.j.SetTotal(len(r.items))
	r.j.SetStageC("整理", fmt.Sprintf("共 %d 首（待整理目录共 %d 首）", len(r.items), res.Total),
		"organize_start", model.NoteParams{"n": len(r.items), "total": res.Total})
	return true
}

// ledger 取入库账本。账本不可用时绝不落位：落位完却没记账，这批文件既失去
// 「整理独占」保护（自动刮削/改名会把整理好的目录冲掉），用户也无法撤销。
// 数据目录偶发不可读时先重试一次，仍然失败就中止任务。
func (r *organizeRun) ledger() *intake.Ledger {
	led, err := intake.Default()
	if err != nil {
		led, err = intake.Default()
	}
	if err == nil {
		return led
	}
	msg := "入库账本不可用，为避免落位后无法撤销，本次未搬动任何文件：" + err.Error()
	r.abort(msg, "organize_ledger_unavailable", model.NoteParams{"detail": err.Error()})
	return nil
}

// runItems 逐项落位并累计结果。
func (r *organizeRun) runItems(led *intake.Ledger) {
	r.sum = organize.Summary{}
	r.details = make([]organizeDetail, 0, 200)
	r.ledgerRef = led
	for i, it := range r.items {
		if r.j.stopRequested() {
			r.j.LogC("warn", "整理已取消或扫描槽位租约已失效，剩余文件未处理", "organize_cancelled")
			r.cancelled = true
			break
		}
		r.processed++
		r.j.Tick(i+1, organize.BaseName(it.Src))
		r.runOne(it)
	}
	// 取消/正常结束都要把最后不足 20 条的批次落盘。
	r.flushLedger()
	r.finish()
}

// organizeOverwrite 只放行规划阶段按 quality/always 明确判为 replace 的同名
// 冲突；Blocked、dup、unknown 以及 skip/skip_lower/skip_unknown 绝不能覆盖。
func organizeOverwrite(it organize.Item) bool {
	return !it.Blocked && it.Conflict == "exists" && it.Verdict == "replace"
}

// organizeWillAttempt 判断执行器是否可能真正移动文件（与 checkPlan 的放行条件一致）。
// 确定只会跳过/拒绝的项不写预写日志，避免大量冲突项产生无意义的日志追加。
func organizeWillAttempt(it organize.Item) bool {
	if it.Src == "" || it.Dst == "" || it.DstDir == "" || it.Blocked {
		return false
	}
	return it.Conflict == "" || organizeOverwrite(it)
}

// runOne 落位一首：执行；成功项先攒批，失败/跳过项立即收口。
func (r *organizeRun) runOne(it organize.Item) {
	if !r.j.scanSlotLeaseValid() {
		return
	}
	// 源大小要在执行前取：落位成功且删源后，源已经不在了。
	srcSize := int64(0)
	if st, err := os.Stat(it.Src); err == nil {
		srcSize = st.Size()
	}
	entry := intake.Entry{
		Source: intake.SourceInbox, Src: it.Src, Dst: it.Dst, Size: srcSize,
		Status: intake.StatusPlaced, JobID: r.j.ID,
	}
	journaled := r.ledgerRef != nil && organizeWillAttempt(it)
	if journaled {
		// 先写轻量预写日志再移动：写失败就不落位，避免出现「文件动了但无记录」。
		prepared, jerr := r.ledgerRef.BeginPending(entry)
		if jerr != nil {
			out := organize.Outcome{Item: it, Status: organize.ExecFailed}
			out.AddNote("organize_ledger_journal_failed", "入库预写日志写入失败，未落位："+jerr.Error(),
				model.NoteParams{"detail": jerr.Error()})
			r.recordOutcome(it, out)
			return
		}
		entry = prepared
	}
	out := organize.ExecuteItem(it, organize.ExecOptions{
		DeleteSource: r.deleteSource, Root: r.root, Overwrite: organizeOverwrite(it),
	})
	if out.Status == organize.ExecPlaced {
		if journaled {
			if jerr := r.ledgerRef.MarkPendingPlaced(entry.ID, out.Sidecars); jerr != nil {
				r.j.LogP("warn", "整理预写日志更新失败（文件已落位，继续记账）："+jerr.Error(),
					"organize_ledger_journal_failed", model.NoteParams{"detail": jerr.Error()})
			}
		}
		entry.Sidecars = out.Sidecars
		r.pending = append(r.pending, pendingIntake{it: it, entry: entry, out: out})
		if len(r.pending) >= organizeLedgerBatch {
			r.flushLedger()
		}
		return
	}
	if journaled && entry.ID != "" {
		if jerr := r.ledgerRef.DiscardPending(entry.ID); jerr != nil {
			r.j.LogP("warn", "清理整理预写日志失败："+jerr.Error(),
				"organize_ledger_journal_failed", model.NoteParams{"detail": jerr.Error()})
		}
	}
	r.recordOutcome(it, out)
}

// flushLedger 批量落盘 pending 中的 placed 记录；失败时整批转为 unknown。
func (r *organizeRun) flushLedger() {
	if len(r.pending) == 0 {
		return
	}
	entries := make([]intake.Entry, 0, len(r.pending))
	for _, p := range r.pending {
		entries = append(entries, p.entry)
	}
	if r.ledgerRef == nil {
		r.failPendingLedger(errors.New("入库账本不可用"))
		return
	}
	saved, err := r.ledgerRef.AddMany(entries)
	if err != nil {
		// 预写日志仍保留，重启后会按目标文件状态恢复为「待核对」。
		r.failPendingLedger(err)
		return
	}
	savedIDs := make([]string, 0, len(saved))
	for _, e := range saved {
		savedIDs = append(savedIDs, e.ID)
	}
	if cerr := r.ledgerRef.CommitPending(savedIDs); cerr != nil {
		// 账本已经落盘，清理日志失败最多导致下次打开时按 ID 去重，不影响本批结果。
		r.j.LogP("warn", "清理整理预写日志失败："+cerr.Error(),
			"organize_ledger_journal_failed", model.NoteParams{"detail": cerr.Error()})
	}
	// 覆盖入库成功后作废旧账本里指向同一目标的记录：否则「最近入库」会重复
	// 显示新旧两条，撤销旧记录还可能把刚覆盖进去的新文件搬走。
	for i, p := range r.pending {
		if organizeOverwrite(p.it) {
			if _, verr := r.ledgerRef.VoidOverwritten(p.entry.Dst, saved[i].ID); verr != nil {
				r.ledgerFailed++
				p.out.Status = organize.ExecUnknown
				p.out.AddNote("intake_ledger_void_failed", "已落位，但旧入库记录作废失败："+verr.Error(),
					model.NoteParams{"detail": verr.Error()})
			}
		}
		r.recordOutcome(p.it, p.out)
	}
	r.pending = nil
}

func (r *organizeRun) failPendingLedger(err error) {
	for _, p := range r.pending {
		// 文件已经搬走，但账本没落盘：标为「待核对（unknown）」而不是 placed，
		// 任务最终也不能以 done 收尾。内存条目仍留在账本里，界面可见。
		r.ledgerFailed++
		p.out.Status = organize.ExecUnknown
		p.out.AddNote("intake_ledger_save_failed", "文件已落位，但入库记账失败："+err.Error(),
			model.NoteParams{"detail": err.Error()})
		r.recordOutcome(p.it, p.out)
	}
	if len(r.pending) > 0 {
		r.j.LogP("warn", "入库记账失败："+err.Error(), "organize_intake_log_failed",
			model.NoteParams{"n": len(r.pending), "detail": err.Error()})
	}
	r.pending = nil
}

// recordOutcome 把最终状态计入汇总、日志与明细；placed 只能在这里计一次。
func (r *organizeRun) recordOutcome(it organize.Item, out organize.Outcome) {
	r.sum.Count(out)
	if out.Note != "" {
		r.j.LogP("warn", fmt.Sprintf("%s：%s", organize.BaseName(it.Src), out.Note), "organize_item_note", noteParams(it, out))
	}
	if len(r.details) < 200 {
		r.details = append(r.details, organizeDetail{
			Src: it.Src, Dst: it.Dst, Status: out.Status, Note: out.Note,
		})
	} else {
		r.truncated++
	}
}

// noteParams 拼日志参数：除中文备注外，把每条可本地化说明摊平进 note_parts。
func noteParams(it organize.Item, out organize.Outcome) model.NoteParams {
	p := model.NoteParams{"name": organize.BaseName(it.Src), "note": out.Note}
	if len(out.Notes) == 0 {
		return p
	}
	parts := make([]model.NoteParams, 0, len(out.Notes))
	for _, n := range out.Notes {
		part := model.NoteParams{"text": n.Text, "note_code": n.Code}
		for k, v := range n.Params {
			part[k] = v
		}
		parts = append(parts, part)
	}
	p["note_parts"] = parts
	return p
}

// finish 写汇总。部分失败也是正常结束：失败项在库里没有半成品，重跑即可重试。
func (r *organizeRun) finish() {
	summary := model.NoteParams{
		"placed": r.sum.Placed, "skipped": r.sum.Skipped,
		"failed": r.sum.Failed, "unknown": r.sum.Unknown,
		"items": r.details, "total": len(r.items),
		"details_truncated": r.truncated, "processed": r.processed,
	}
	if r.ledgerFailed > 0 {
		summary["ledger_failed"] = r.ledgerFailed
	}
	if r.cancelled {
		left := len(r.items) - r.processed
		summary["cancelled"] = true
		summary["unprocessed"] = left
		r.j.SetSummary(summary)
		if r.ledgerFailed > 0 {
			// 取消只说明「剩余没跑完」，不代表已落位的都记好了账；有记账失败时
			// 必须单独点明，否则用户只看「已取消」会以为撤销记录完整可用。
			r.j.SetStageC("已取消（有记账失败）", fmt.Sprintf("已处理 %d 首，剩余 %d 首未动；落位 %d，跳过 %d，失败 %d，待确认 %d（其中 %d 首入库记账失败）",
				r.processed, left, r.sum.Placed, r.sum.Skipped, r.sum.Failed, r.sum.Unknown, r.ledgerFailed), "organize_cancelled_ledger_failed",
				model.NoteParams{"n": r.processed, "left": left, "placed": r.sum.Placed, "skipped": r.sum.Skipped, "failed": r.sum.Failed,
					"unknown": r.sum.Unknown, "ledger_failed": r.ledgerFailed})
			r.j.SetStatus("cancelled")
			return
		}
		r.j.SetStageC("已取消", fmt.Sprintf("已处理 %d 首，剩余 %d 首未动；落位 %d，跳过 %d，失败 %d，待确认 %d",
			r.processed, left, r.sum.Placed, r.sum.Skipped, r.sum.Failed, r.sum.Unknown), "organize_cancelled",
			model.NoteParams{"n": r.processed, "left": left, "placed": r.sum.Placed, "skipped": r.sum.Skipped, "failed": r.sum.Failed, "unknown": r.sum.Unknown})
		r.j.SetStatus("cancelled")
		return
	}
	r.j.SetSummary(summary)
	if r.ledgerFailed > 0 {
		r.j.SetStageC("完成（有记账失败）", fmt.Sprintf("落位 %d 首，跳过 %d，失败 %d，待核对 %d（其中 %d 首入库记账失败）",
			r.sum.Placed, r.sum.Skipped, r.sum.Failed, r.sum.Unknown, r.ledgerFailed), "organize_ledger_failed",
			model.NoteParams{"placed": r.sum.Placed, "skipped": r.sum.Skipped, "failed": r.sum.Failed,
				"unknown": r.sum.Unknown, "ledger_failed": r.ledgerFailed})
		r.j.SetStatus("error")
		return
	}
	r.j.SetStageC("完成", fmt.Sprintf("落位 %d 首，跳过 %d，失败 %d，待确认 %d",
		r.sum.Placed, r.sum.Skipped, r.sum.Failed, r.sum.Unknown), "organize_done",
		model.NoteParams{"placed": r.sum.Placed, "skipped": r.sum.Skipped, "failed": r.sum.Failed, "unknown": r.sum.Unknown})
	r.j.SetStatus("done")
}
