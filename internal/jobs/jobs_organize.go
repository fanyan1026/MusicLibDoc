package jobs

// 整理入库任务：规划 → 逐个落位 → 记账。
//
// 与扫描/全自动共用 扫描槽位：整理期间 watcher 的增量扫描抢不到槽位，
// 不会把「目录刚建、文件刚复制一半」的中间态扫进库；整理结束释放槽位后，
// watcher 的防抖重试自然会把落位目录扫进来，交给后面的刮削。

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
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

// organizeLedgerBatchDefault 是入库账本的默认批量提交条数（设置项 organize.ledger_batch）。
// 逐首 Add 会把整份 intake.json 重写 N 遍；每批落盘一次，降低大库整理的 O(N²) 写放大。
// 落位前已把单条记录写入轻量预写日志（intake.json.pending），批量提交或丢弃后再清理；
// 因此崩溃最多让当前这一小批恢复为「待核对」，不再丢失撤销记录。
const organizeLedgerBatchDefault = 20
const organizeLedgerBatchMax = 200

// organizeResolvedIntakeHash 给待核对记录补内容指纹：优先复用执行结果自带的哈希，
// 没有时（例如发布结果不明的分支）对当前目标文件补算一次，供后续撤销校验。
func organizeResolvedIntakeHash(dst, outHash string) string {
	if outHash != "" {
		return outHash
	}
	if dst == "" {
		return ""
	}
	if h, err := intake.HashFile(dst); err == nil {
		return h
	}
	return ""
}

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

	org    organize.Config
	policy *store.RootPolicy
	root   string
	inbox  string
	// folder 非空时只处理待整理目录下该子目录（含更深层）的文件；用于预览页
	// 选中某个文件夹后只整理当前范围，避免误把整个 inbox 的文件搬走/删源。
	folder string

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
	ledgerBatch  int
	cancelled    bool
}

// ledgerBatchSize 返回本次任务使用的账本批大小；未配置或非法值回落默认 20。
func (r *organizeRun) ledgerBatchSize() int {
	if r.ledgerBatch >= 1 && r.ledgerBatch <= organizeLedgerBatchMax {
		return r.ledgerBatch
	}
	return organizeLedgerBatchDefault
}

// StartOrganize 启动一次整理入库。override 是调用方带来的整理配置快照
// （用户改了表单但没点保存），为空则用已保存配置。返回 nil 表示已有重任务在跑。
func (m *Manager) StartOrganize(deleteSource bool, title string, override json.RawMessage) *Job {
	return m.StartOrganizeScoped(deleteSource, title, override, "")
}

// StartOrganizeScoped 启动一次限定目录范围的整理入库；folder 为空表示整个
// 待整理目录。范围由 HTTP 层校验位于 inbox 内，这里再按源文件路径过滤一次，
// 保证 delete_source 只作用于所选目录。
func (m *Manager) StartOrganizeScoped(deleteSource bool, title string, override json.RawMessage, folder string) *Job {
	scanLease, scanMeta, ok := reserveScanJobSlot()
	if !ok {
		return nil
	}
	j := m.newJobEx(core.OrDefault(title, "整理入库"), "organize", true, func(j *Job) {
		attachScanLease(j, scanLease, scanMeta)
	})
	r := &organizeRun{j: j, deleteSource: deleteSource, override: decodeRawObject(override), folder: strings.TrimSpace(folder)}
	return m.SubmitTask(j, r)
}

// Run 实现 jobruntime.Task：幂等释放槽位后执行整理。
func (r *organizeRun) Run(j *Job) {
	var slotReleased atomic.Bool
	releaseSlot := func() {
		if slotReleased.CompareAndSwap(false, true) {
			j.ReleaseQueuedSlots()
		}
	}
	defer releaseSlot()
	r.execute()
}

// execute 预检 → 收集 → 取账本 → 逐项落位。
func (r *organizeRun) execute() {
	snap := r.configSnapshot()
	r.org = organize.ConfigFromSnapshot(snap)
	r.root = r.org.Root
	r.inbox = r.org.Inbox
	r.ledgerBatch = r.org.LedgerBatch
	if r.root != "" {
		r.policy = snap.RootPolicyForRoots([]string{r.root})
	}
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

// configSnapshot 返回本次整理使用的配置快照。无请求级覆盖时直接复用全局
// 类型化快照；只有带 JSON 覆盖参数时才对 organize 子树做合并，不污染全局配置。
func (r *organizeRun) configSnapshot() *store.Config {
	return store.LoadConfigSnapshot().WithOrganizeOverride(r.override)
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
	res, err := organize.Collect(r.org, organizeExecuteLimit)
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
	if r.folder != "" {
		items := res.Items[:0]
		for _, it := range res.Items {
			if store.RelateLexical(it.Src, r.folder) == store.PathInside {
				items = append(items, it)
			}
		}
		res.Items = items
		// res.Total 保留整批待整理目录的总数：任务摘要与日志用
		// 「共 N 首（待整理目录共 M 首）」同时说明本次范围数与全局总数，
		// 不能把 M 覆盖成范围内数量而丢失全局信息。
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

// runItems 按批预写日志并逐项落位：每批最多 organizeLedgerBatch 项，先一次
// write+fsync 写完本批所有 begin 记录再执行，把 NAS 上每首两次 fsync 降为
// 每批一次；未执行/跳过项的预写记录在批末用一条 done 统一收口。
func (r *organizeRun) runItems(led *intake.Ledger) {
	r.sum = organize.Summary{}
	r.details = make([]organizeDetail, 0, 200)
	r.ledgerRef = led
	for i := 0; i < len(r.items) && !r.cancelled; {
		if r.stopWithLog() {
			break
		}
		j := i + r.ledgerBatchSize()
		if j > len(r.items) {
			j = len(r.items)
		}
		r.runBatch(led, i, j)
		i = j
	}
	// 取消/正常结束都要把最后不足 20 条的批次落盘。
	r.flushLedger()
	r.finish()
}

func (r *organizeRun) stopWithLog() bool {
	if !r.j.stopRequested() {
		return false
	}
	r.j.LogC("warn", "整理已取消或扫描槽位租约已失效，剩余文件未处理", "organize_cancelled")
	r.cancelled = true
	return true
}

// runBatch 为 [from,to) 预写整批日志、逐项执行，并统一收口未执行/未落位项。
func (r *organizeRun) runBatch(led *intake.Ledger, from, to int) {
	attempts := map[int]bool{}
	prepared := map[int]intake.Entry{}
	var batchEntries []intake.Entry
	var batchIdxs []int
	for k := from; k < to; k++ {
		if organizeWillAttempt(r.items[k]) {
			attempts[k] = true
			batchEntries = append(batchEntries, r.newLedgerEntry(r.items[k]))
			batchIdxs = append(batchIdxs, k)
		}
	}
	var beginErr error
	if len(batchEntries) > 0 {
		saved, berr := led.BeginPendingBatch(batchEntries)
		if berr != nil {
			beginErr = berr
		} else {
			for n, e := range saved {
				prepared[batchIdxs[n]] = e
			}
		}
	}
	discardIDs := r.executeBatch(from, to, attempts, prepared, beginErr)
	// 批内因取消/中断剩下的预写项没有执行，目标仍保持原状，与跳过项一起收口。
	for _, entry := range prepared {
		discardIDs = append(discardIDs, entry.ID)
	}
	if len(discardIDs) > 0 {
		if derr := led.DiscardPendingMany(discardIDs); derr != nil {
			r.j.LogP("warn", "清理整理预写日志失败："+derr.Error(),
				"organize_ledger_journal_failed", model.NoteParams{"detail": derr.Error()})
		}
	}
	r.flushLedger()
}

func (r *organizeRun) executeBatch(from, to int, attempts map[int]bool, prepared map[int]intake.Entry, beginErr error) []string {
	var discardIDs []string
	for k := from; k < to; k++ {
		if r.stopWithLog() {
			break
		}
		r.processed++
		r.j.Tick(k+1, organize.BaseName(r.items[k].Src))
		if !attempts[k] {
			r.runOne(r.items[k])
			continue
		}
		if beginErr != nil {
			r.recordJournalFailure(r.items[k], beginErr)
			continue
		}
		if id := r.runOnePrepared(r.items[k], prepared[k], true); id != "" {
			discardIDs = append(discardIDs, id)
		}
		delete(prepared, k)
	}
	return discardIDs
}

func (r *organizeRun) newLedgerEntry(it organize.Item) intake.Entry {
	// 源大小/修改时间要在执行前取：落位成功且删源后，源已经不在了。
	// stat 失败时大小记 -1（未知），不能记 0 让撤销误以为可以跳过校验。
	// 内容哈希不在这里预读源文件：执行器复制时流式计算，落位成功后从
	// Outcome.Hash 直接回填，避免 NAS 上源文件被完整多读一遍。
	srcSize, srcMTime := int64(-1), int64(0)
	if st, err := os.Stat(it.Src); err == nil {
		srcSize = st.Size()
		srcMTime = st.ModTime().UnixNano()
	}
	return intake.Entry{
		Source: intake.SourceInbox, Src: it.Src, Dst: it.Dst, Size: srcSize, MTime: srcMTime,
		DstSize: srcSize, DstMTime: srcMTime,
		Status: intake.StatusPlaced, JobID: r.j.ID,
	}
}

func (r *organizeRun) recordJournalFailure(it organize.Item, jerr error) {
	out := organize.Outcome{Item: it, Status: organize.ExecFailed}
	out.AddNote("organize_ledger_journal_failed", "入库预写日志写入失败，未落位："+jerr.Error(),
		model.NoteParams{"detail": jerr.Error()})
	r.recordOutcome(it, out)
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

// runOne 落位单首（供单测及批预写失败后的非落位项使用）：先写 begin 预写日志
// 再执行；成功项先攒批，失败/跳过项立即收口。
func (r *organizeRun) runOne(it organize.Item) {
	if !r.j.scanSlotLeaseValid() {
		return
	}
	journaled := r.ledgerRef != nil && organizeWillAttempt(it)
	if journaled {
		// 先写轻量预写日志再移动：写失败就不落位，避免出现「文件动了但无记录」。
		prepared, jerr := r.ledgerRef.BeginPending(r.newLedgerEntry(it))
		if jerr != nil {
			r.recordJournalFailure(it, jerr)
			return
		}
		if id := r.runOnePrepared(it, prepared, true); id != "" {
			if derr := r.ledgerRef.DiscardPending(id); derr != nil {
				r.j.LogP("warn", "清理整理预写日志失败："+derr.Error(),
					"organize_ledger_journal_failed", model.NoteParams{"detail": derr.Error()})
			}
		}
		return
	}
	r.runOnePrepared(it, intake.Entry{}, false)
}

// runOnePrepared 执行一个已预写（或无需预写）的规划项。返回非空 ID 表示该项
// 未落位、调用方需收口对应的 begin 记录（批内统一 DiscardPendingMany）。
// organizeExecuteItem 保留为可替换入口，测试可注入执行结果（如覆盖发布结果不明）。
var organizeExecuteItem = organize.ExecuteItem

func (r *organizeRun) runOnePrepared(it organize.Item, entry intake.Entry, journaled bool) string {
	out := organizeExecuteItem(it, organize.ExecOptions{
		DeleteSource: r.deleteSource, Root: r.root, Policy: r.policy, Overwrite: organizeOverwrite(it), Alive: r.j.scanSlotLeaseValid, ComputeHash: true,
	})
	if out.Status == organize.ExecPlaced {
		// 随行文件与内容哈希在 flushLedger 里与整批 settle 一起落预写日志（一次 fsync），
		// 不再逐首 MarkPendingPlaced 造成 NAS 上每首一次 fsync。哈希来自执行器复制时
		// 的流式计算，零额外读盘；注入执行器/异常分支未带哈希时补读一次目标文件。
		entry.Sidecars = out.Sidecars
		hash := organizeResolvedIntakeHash(it.Dst, out.Hash)
		if hash == "" {
			// 新落位记录必须有内容指纹，不能写一条无哈希的 placed 记录；目标已落位
			// 则降级为待核对记录，保留文件与账本互斥关系，等待人工确认。
			out.Status = organize.ExecUnknown
			out.TargetMayBeNew = true
			out.Hash = ""
			out.AddNote("intake_note_organize_unknown", "文件已落位，但无法读取内容指纹，已转为待核对", nil)
		} else {
			out.Hash = hash
			entry.Hash, entry.DstHash = hash, hash
			r.pending = append(r.pending, pendingIntake{it: it, entry: entry, out: out})
			if len(r.pending) >= r.ledgerBatchSize() {
				r.flushLedger()
			}
			return ""
		}
	}
	if journaled && entry.ID != "" {
		if out.Status == organize.ExecUnknown && out.TargetMayBeNew {
			// 覆盖发布结果不明且目标可能已是新文件：不能丢弃预写日志，也不能让
			// 旧账本记录继续指向同一目标；立刻落一条待核对记录并在同一次账本保存里
			// 作废旧记录。写盘失败时 RecordUnresolved 仍保留内存中的互斥视图，
			// 预写日志保留到重启由恢复流程重试持久化。
			unknown := entry
			unknown.Status = intake.StatusUnknown
			unknown.Note = out.Note
			if hash := organizeResolvedIntakeHash(it.Dst, out.Hash); hash != "" {
				unknown.Hash, unknown.DstHash = hash, hash
			}
			if len(out.Notes) > 0 {
				unknown.NoteParts = make([]intake.NotePart, 0, len(out.Notes))
				for _, n := range out.Notes {
					unknown.NoteParts = append(unknown.NoteParts, intake.NotePart{
						Text: n.Text, Code: n.Code, Params: n.Params,
					})
				}
			} else if out.Note != "" {
				unknown.NoteParts = []intake.NotePart{{
					Text: out.Note, Code: "intake_note_organize_unknown",
				}}
			}
			if _, uerr := r.ledgerRef.RecordUnresolved(unknown, true); uerr != nil {
				r.ledgerFailed++
				r.j.LogP("warn", "整理结果不明项记账失败（预写日志保留待恢复）："+uerr.Error(),
					"organize_ledger_save_failed", model.NoteParams{"detail": uerr.Error()})
			} else if cerr := r.ledgerRef.CommitPending([]string{entry.ID}); cerr != nil {
				r.j.LogP("warn", "清理整理预写日志失败："+cerr.Error(),
					"organize_ledger_journal_failed", model.NoteParams{"detail": cerr.Error()})
			}
			r.recordOutcome(it, out)
			return ""
		}
		r.recordOutcome(it, out)
		return entry.ID
	}
	r.recordOutcome(it, out)
	return ""
}

// flushLedger 批量落盘 pending 中的 placed 记录；失败时整批转为 unknown。
func (r *organizeRun) flushLedger() {
	if len(r.pending) == 0 {
		return
	}
	entries := make([]intake.Entry, 0, len(r.pending))
	overwrite := make([]bool, 0, len(r.pending))
	settles := make([]intake.PendingSettle, 0, len(r.pending))
	for _, p := range r.pending {
		entries = append(entries, p.entry)
		overwrite = append(overwrite, organizeOverwrite(p.it))
		if p.entry.ID != "" {
			settles = append(settles, intake.PendingSettle{ID: p.entry.ID, Sidecars: p.out.Sidecars, SidecarsSet: true, Hash: p.out.Hash})
		}
	}
	if r.ledgerRef == nil {
		r.failPendingLedger(errors.New("入库账本不可用"))
		return
	}
	// 整批 settle（随行文件列表与落位内容指纹）一次 write + 一次 fsync；失败只记告警，
	// 文件已经落位，继续走账本落盘（恢复时最多少带随行文件或哈希，不影响音频撤销）。
	if len(settles) > 0 {
		if serr := r.ledgerRef.MarkPendingPlacedBatch(settles); serr != nil {
			r.j.LogP("warn", "整理预写日志更新失败（文件已落位，继续记账）："+serr.Error(),
				"organize_ledger_journal_failed", model.NoteParams{"detail": serr.Error()})
		}
	}
	// 覆盖项的新记录写入与旧同目标记录作废在同一个账本事务里完成：不存在
	// 「新记录已落盘、旧记录仍活跃」的中间窗口；失败时 AddManyWithSupersede
	// 保留内存 unknown + 旧记录 superseded 视图，预写日志留给重启恢复兜底。
	saved, err := r.ledgerRef.AddManyWithSupersede(entries, overwrite)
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
	for _, p := range r.pending {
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
