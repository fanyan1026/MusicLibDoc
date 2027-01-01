package jobs

// 自动入库：下载器把文件丢进「待整理」后，服务端定时扫描这个目录，
// 只把「艺人/专辑/标题识别得出来、目标路径可算、符合覆盖策略」的曲目
// 自动放进音乐库；缺标签、路径冲突（策略未放行的）、来源不稳定的文件一律原地不动。
// 每次只处理一小批，避免 NAS 上突然几千首把磁盘和扫描槽位打满。

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/notify"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

const (
	autoIngestInterval = 60 * time.Second
	autoIngestBatch    = 20
)

var (
	autoIngestMu     sync.Mutex
	autoIngestCancel context.CancelFunc
	autoIngestDone   chan struct{}
)

// 完整性校验失败的文件按「路径 + 大小 + 修改时间」记忆：文件没变化前
// 不重复跑 ffmpeg；用户补完文件后指纹变化，会自然重试。
var autoIngestIntegrityFailures sync.Map

// stat 失败时拿不到大小/修改时间，用不可能出现的负数指纹表示「路径不可读」。
var ingestStatErrorSig = integrityFailureSig{Size: -1, MTime: -1}

// notifiedFailure 记一次「已通知」的失败及发生时间。
type notifiedFailure struct {
	Sig integrityFailureSig
	At  time.Time
}

// 已通知过的失败指纹：路径冲突、权限不足这类失败每轮都会重试，文件会一直
// 留在待整理。同一个文件版本只通知一次，避免每 60 秒重复推送同一条。
var autoIngestNotifiedFailures sync.Map

// 清理节流：失败记录很少，不需要每分钟都去 stat 一遍。
var ingestNotifiedPruneAt time.Time

func noteIngestFailure(path string, sig integrityFailureSig) bool {
	if prev, ok := autoIngestNotifiedFailures.Load(path); ok {
		if nf, ok := prev.(notifiedFailure); ok && nf.Sig == sig {
			return false
		}
	}
	autoIngestNotifiedFailures.Store(path, notifiedFailure{Sig: sig, At: time.Now()})
	return true
}

// pruneNotifiedFailures 在文件被删除/改动后清掉「已通知」结论，
// 让下一次真实失败仍能通知；最多每小时扫一次。
func pruneNotifiedFailures() {
	now := time.Now()
	if now.Sub(ingestNotifiedPruneAt) < time.Hour {
		return
	}
	ingestNotifiedPruneAt = now
	autoIngestNotifiedFailures.Range(func(k, v any) bool {
		path, ok := k.(string)
		if !ok {
			autoIngestNotifiedFailures.Delete(k)
			return true
		}
		nf, ok := v.(notifiedFailure)
		if !ok {
			autoIngestNotifiedFailures.Delete(path)
			return true
		}
		st, err := os.Stat(path)
		if err != nil {
			// 只有文件真的不在了才遗忘。EACCES/EIO 等仍要保留记录，
			// 否则不可读的文件会每轮被当成「新失败」重复通知。
			if errors.Is(err, fs.ErrNotExist) {
				autoIngestNotifiedFailures.Delete(path)
			}
			return true
		}
		if st.IsDir() || integritySigOf(st.Size(), st.ModTime().Unix()) != nf.Sig {
			autoIngestNotifiedFailures.Delete(path)
		}
		return true
	})
}

// pruneIntegrityFailures 清理已经失效的失败缓存：文件删掉/改名/被补完，
// 或者大小、修改时间变化，都应该丢掉旧结论，下一轮重新判定。
func pruneIntegrityFailures() {
	autoIngestIntegrityFailures.Range(func(k, v any) bool {
		path, ok := k.(string)
		if !ok {
			autoIngestIntegrityFailures.Delete(k)
			return true
		}
		memo, ok := v.(integrityMemo)
		st, err := os.Stat(path)
		if !ok || err != nil || st.IsDir() || memo.Sig != integritySigOf(st.Size(), st.ModTime().Unix()) {
			autoIngestIntegrityFailures.Delete(path)
		}
		return true
	})
}

// StartAutoIngest 启动后台轮询。开关在配置里（organize.auto_ingest），默认关闭。
// 轮询本身是进程级单例，由 Manager 注入不改变轮询生命周期。
func (m *Manager) StartAutoIngest() {
	m.StartAutoIngestContext(context.Background())
}

// StartAutoIngestContext 启动后台自动入库轮询；ctx 取消后轮询循环退出。
// 运行中重复调用是幂等 no-op；停止后再次调用会重新拉起。
func (m *Manager) StartAutoIngestContext(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	autoIngestMu.Lock()
	if autoIngestCancel != nil { // 运行中：幂等，不覆盖现有实例
		autoIngestMu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	autoIngestCancel, autoIngestDone = cancel, done
	autoIngestMu.Unlock()
	go func() {
		defer func() {
			autoIngestMu.Lock()
			if autoIngestDone == done { // 只清自己这轮，防止旧实例误清新实例
				autoIngestCancel, autoIngestDone = nil, nil
			}
			autoIngestMu.Unlock()
			close(done)
		}()
		// 启动后先等一轮，让扫描/登录等初始化完成，不要抢启动时的磁盘。
		timer := time.NewTimer(autoIngestInterval)
		defer timer.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-timer.C:
			}
			if runCtx.Err() != nil {
				return
			}
			// 单轮兜底：一轮主逻辑 panic 不该带走整个轮询循环。
			func() {
				defer store.RecoverLog("自动入库轮询", nil)
				runAutoIngestOnceContext(runCtx)
			}()
			timer.Reset(autoIngestInterval)
		}
	}()
}

// beginStopAutoIngest 取消自动入库轮询并返回退出通道；正在执行的一轮会在当前
// 文件落位完成后尽快停止，不再处理后续文件，更不会开启下一轮。调用方按需
// 限时等待该通道（见 StopBackgroundContext）。
func beginStopAutoIngest() chan struct{} {
	autoIngestMu.Lock()
	cancel, done := autoIngestCancel, autoIngestDone
	autoIngestMu.Unlock()
	if cancel != nil {
		cancel()
	}
	return done
}

// autoIngestRun 是一轮自动入库的执行状态：配置、规划结果、账本与计数。
type autoIngestRun struct {
	ctx    context.Context
	org    organize.Config
	policy *store.RootPolicy
	res    *organize.CollectResult

	delay           time.Duration
	deleteSource    bool
	verifyIntegrity bool
	ffmpegPath      string
	led             *intake.Ledger
	reverted        map[string]intake.SourceStamp // 用户主动撤销的源：未变化前不再自动入库
	superseded      map[string]intake.SourceStamp // 被新入库覆盖作废的旧源：未变化前也不重放，避免来回覆盖
	handled         map[string]intake.SourceStamp // 已成功入库的源（placed/scanned）：未变化前不重复搬运

	placed, skipped, failed, newFailed int
	processed, integrityChecks         int
	firstFail                          string
	leaseToken                         uint64
	// leaseEnforced 仅在 prepare 真正申请到扫描槽位后启用；直接构造夹具的单测
	// 不走 prepare，不能因为 token 为 0 就判成租约失效。
	leaseEnforced bool
	// 本轮落位过的目录：结束后登记补扫，否则监控关闭 / 远程挂载时
	// 「已入库 N 首」只是账本状态，曲库里一首都不会出现。
	rescanDirs map[string]bool
}

// runAutoIngestOnce 跑一轮自动入库：每分钟由定时器调用，不占任务队列。
func runAutoIngestOnce() {
	runAutoIngestOnceContext(context.Background())
}

func runAutoIngestOnceContext(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	r := &autoIngestRun{ctx: ctx}
	r.run()
}

// stopped 表示轮询已被取消：在文件之间检查，避免优雅关闭时继续搬下一首。
func (r *autoIngestRun) stopped() bool {
	return r != nil && r.ctx != nil && r.ctx.Err() != nil
}

func (r *autoIngestRun) run() {
	if !r.prepare() {
		return
	}
	// 与扫描/手动整理共用槽位：拿到后必须在整轮结束时释放。
	defer r.releaseScanSlot()
	if r.stopped() {
		return
	}
	if !r.openLedger() {
		return
	}
	// 清掉已经删除/改名/被补完的失败缓存，避免 sync.Map 只增不减。
	// 文件还在但大小或修改时间变了，也删除，让下一轮重新校验。
	pruneIntegrityFailures()
	pruneNotifiedFailures()
	if r.stopped() || !r.collect() {
		return
	}
	r.collectLoop()
	// 即使本轮因停服被取消，已落位文件的日志/通知与补扫登记也不能跳过；
	// 补扫循环此时可能正随同一次停服取消，目录由关闭流程持久化到下次启动。
	r.finishRun()
}

func (r *autoIngestRun) finishRun() {
	r.notify()
	r.requestRescan()
}

// requestRescan 把本轮落位过的目录交给补扫队列；扫描槽位 还握在手里，
// 常驻循环会在槽位释放后再跑。
func (r *autoIngestRun) requestRescan() {
	if len(r.rescanDirs) == 0 {
		return
	}
	dirs := make([]string, 0, len(r.rescanDirs))
	for d := range r.rescanDirs {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	RequestRescan(dirs...)
}

// prepare 读配置、确认开关、抢扫描槽位并做完整性工具前置检查。
func (r *autoIngestRun) prepare() bool {
	snap := store.LoadConfigSnapshot()
	r.org = organize.ConfigFromSnapshot(snap)
	if !r.org.AutoIngest {
		return false
	}
	// 与扫描/手动整理共用槽位；统一走带 TTL 的 lease，卡死时清理器可以回收，
	// 本轮 worker 通过 lease 校验发现失效后不再继续搬文件。
	token, ok := ClaimScanSlot("auto-ingest")
	if !ok {
		return false
	}
	r.leaseToken = token
	r.leaseEnforced = true
	r.delay = r.org.AutoIngestDelay
	r.deleteSource = r.org.DeleteSource
	if r.org.Root != "" {
		r.policy = snap.RootPolicyForRoots([]string{r.org.Root})
	}
	verify := r.org.VerifyIntegrity
	ic := intake.IntegrityConfig{FFmpegPath: r.org.FFmpegPath, Verify: &verify}
	r.verifyIntegrity = integrityEnabled(ic)
	if !r.verifyIntegrity {
		return true
	}
	p, ferr := resolveFFmpeg(ic.FFmpegPath)
	if ferr != nil {
		// 开着完整性校验却找不到 ffmpeg 时不能放行：宁可原地等配置，
		// 也不要把可能只写了一半的文件搬进乐库。
		warnFFmpegMissing("自动入库已暂停：完整性校验开启，但" + ferr.Error())
		r.releaseScanSlot()
		return false
	}
	r.ffmpegPath = p
	return true
}

// releaseScanSlot 幂等释放本轮持有的扫描槽位 lease；迟到的旧持有者不能清掉
// 新任务刚抢到的 扫描槽位。
func (r *autoIngestRun) releaseScanSlot() {
	if r.leaseToken == 0 {
		return
	}
	token := r.leaseToken
	r.leaseToken = 0
	r.leaseEnforced = false
	ReleaseScanSlot("auto-ingest", token)
}

// leaseValid 确认本轮仍持有扫描槽位租约；被回收后旧 worker 必须停止落位/写账本。
func (r *autoIngestRun) leaseValid() bool {
	if !r.leaseEnforced {
		return true
	}
	return r.leaseToken != 0 && ScanSlotLeaseValid("auto-ingest", r.leaseToken)
}

// renewScanSlotLease 每处理一项前续租；阻塞在 IO 里没有续租，TTL 到期后可被回收。
func (r *autoIngestRun) renewScanSlotLease() {
	if r.leaseToken != 0 {
		RenewScanSlot("auto-ingest", r.leaseToken)
	}
}

// openLedger 取入库账本与「已被撤销」集合。账本不可用时不搬任何文件。
func (r *autoIngestRun) openLedger() bool {
	led, err := intake.Default()
	if err != nil {
		store.Logf("WARN", "Auto import: intake ledger unavailable; not moving any files this run: "+err.Error())
		return false
	}
	r.led = led
	// 用户刚撤销回待整理的文件不能再自动搬一遍，否则「撤销」永远撤不掉。
	r.reverted = autoIngestReverted(led)
	// 被同类目标的新文件覆盖作废的旧源同样不能原样重放：否则旧文件会在下一轮
	// 覆盖回去，和新文件来回拉锯。
	r.superseded = autoIngestSuperseded(led)
	// delete_source=false 时源文件会留在待整理目录：已成功入库（placed/scanned）
	// 且之后未变化的源不能再自动搬一遍，否则每轮都会重复落位/覆盖并重复通知。
	r.handled = autoIngestHandled(led)
	return true
}

// collect 在规划阶段就按账本抑制表过滤已处理源。过滤发生在 limit 截断前，
// 否则 delete_source=false 时前 500 个已入库源会把后面的新文件永久饿死。
func (r *autoIngestRun) collect() bool {
	cfg := r.org
	reverted, superseded, handled := r.reverted, r.superseded, r.handled
	cfg.Allowed = func(p string) bool {
		return !autoIngestWasReverted(p, reverted) &&
			!autoIngestWasReverted(p, superseded) &&
			!autoIngestWasReverted(p, handled)
	}
	res, err := organize.Collect(cfg, organize.DefaultLimit)
	if err != nil {
		store.Logf("WARN", "Auto import: failed to read inbox: "+err.Error())
		return false
	}
	r.res = res
	return true
}

// collectLoop 逐项过三关（撤销/未就绪/完整性）后落位，每轮最多落 autoIngestBatch 首。
func (r *autoIngestRun) collectLoop() {
	for _, it := range r.res.Items {
		if r.processed >= autoIngestBatch || r.stopped() {
			return
		}
		if !r.leaseValid() {
			store.Logf("WARN", "Auto import: scan slot lease expired; stopped before moving more files")
			return
		}
		r.renewScanSlotLease()
		if !r.accept(it) {
			continue
		}
		ok, stop := r.integrityGate(it)
		if stop {
			return
		}
		if !ok || !r.leaseValid() || r.stopped() {
			continue
		}
		r.processed++
		r.placeOne(it)
	}
}

// accept 判断这一项是否该处理：撤销/已入库未变化/还没稳定的都跳过。
func (r *autoIngestRun) accept(it organize.Item) bool {
	if autoIngestWasReverted(it.Src, r.reverted) || autoIngestWasReverted(it.Src, r.superseded) ||
		autoIngestWasReverted(it.Src, r.handled) {
		r.skipped++
		return false
	}
	if !autoIngestReady(it, r.delay) {
		r.skipped++
		return false
	}
	return true
}

// integrityGate 完整性校验前置：读大小/时间 → 命中失败缓存则跳过（不再解码）
// → 解码预算用尽则停止本轮 → 判 OK/Bad/Unknown。
//
// 返回 (是否可继续落位, 是否停止本轮)。命中失败缓存不计入解码预算：
// 否则坏文件会占满预算，把后面的正常文件永久饿住。
func (r *autoIngestRun) integrityGate(it organize.Item) (bool, bool) {
	if !r.verifyIntegrity {
		return true, false
	}
	st, statErr := os.Stat(it.Src)
	if statErr != nil {
		r.recordFail(it.Src, ingestStatErrorSig, fileBase(it.Src)+"："+statErr.Error(), true)
		return false, false
	}
	sig := integritySigOf(st.Size(), st.ModTime().Unix())
	if prev, ok := autoIngestIntegrityFailures.Load(it.Src); ok {
		if m, ok := prev.(integrityMemo); ok && m.Sig == sig {
			// 上次已经判定不完整/无法判定，文件还是原样：不再重复解码。
			r.skipped++
			return false, false
		}
	}
	if r.integrityChecks >= autoIngestBatch {
		return false, true
	}
	r.integrityChecks++
	status, reason := evaluateIntegrity(r.ffmpegPath, it.Src)
	if status == integrityOK {
		autoIngestIntegrityFailures.Delete(it.Src)
		return true, false
	}
	autoIngestIntegrityFailures.Store(it.Src, integrityMemo{Sig: sig, Status: status, Reason: reason})
	if status != integrityBad {
		r.skipped++
		store.Logf("WARN", fmt.Sprintf("Auto import: cannot determine integrity for %s; left in place: %s", fileBase(it.Src), reason))
		return false, false
	}
	// 判定不完整：计入失败并留第一条原因，但不写「已通知」缓存（沿用原口径）。
	r.recordFail(it.Src, integritySigOf(st.Size(), st.ModTime().Unix()), fileBase(it.Src)+"："+reason, false)
	store.Logf("WARN", fmt.Sprintf("Auto import: %s failed the integrity check; left in place: %s", fileBase(it.Src), reason))
	return false, false
}

// placeOne 落位一首并记账；统计按落位结果分三类。
func (r *autoIngestRun) placeOne(it organize.Item) {
	if !r.leaseValid() {
		return
	}
	st, statErr := os.Stat(it.Src)
	if statErr != nil {
		r.recordFail(it.Src, ingestStatErrorSig, fileBase(it.Src)+"："+statErr.Error(), true)
		return
	}
	failSig := integritySigOf(st.Size(), st.ModTime().Unix())
	if r.led == nil {
		r.recordFail(it.Src, failSig, fileBase(it.Src)+"：入库账本不可用，未移动文件", true)
		return
	}
	// 移动前先写轻量预写日志：写失败绝不能落位，否则进程崩溃或账本写盘失败后
	// 文件已在曲库中却没有任何可恢复的撤销记录。ID/At 随预写一起确定，后续
	// 落盘账本、settle 行与恢复条目都复用同一个 ID。
	prepared, jerr := r.led.BeginPending(intake.Entry{
		Source:   intake.SourceAuto,
		Src:      it.Src,
		Dst:      it.Dst,
		Size:     st.Size(),
		MTime:    st.ModTime().UnixNano(),
		DstSize:  st.Size(),
		DstMTime: st.ModTime().UnixNano(),
		Status:   intake.StatusPlaced,
	})
	if jerr != nil {
		detail := fileBase(it.Src) + "：落位前写入预写日志失败，未移动文件：" + jerr.Error()
		r.recordFail(it.Src, failSig, detail, true)
		store.Logf("WARN", "Auto import: failed to write the intake intent journal; file left in place: "+jerr.Error())
		return
	}
	out := organize.ExecuteItem(it, organize.ExecOptions{
		DeleteSource: r.deleteSource, Root: r.res.Root, Policy: r.policy, Overwrite: organizeOverwrite(it), Alive: r.leaseValid, ComputeHash: true,
	})
	r.settlePlacementWithPending(it, failSig, st.Size(), st.ModTime().UnixNano(), out, prepared)
}

// settlePlacement 保留给无需预写日志的直接调用（单元测试夹具）。
func (r *autoIngestRun) settlePlacement(it organize.Item, failSig integrityFailureSig, size, mtime int64, out organize.Outcome) {
	r.settlePlacementWithPending(it, failSig, size, mtime, out, intake.Entry{})
}

// settlePlacementWithPending 按执行结果统计、记账并记录告警：unknown 必须按失败通知，
// 不能和普通跳过一样静默吞掉（失败原因里可能带隐藏备份路径，需要人工恢复）。
// prepared 为 BeginPending 返回的条目；为零值表示本次没有预写日志。
func (r *autoIngestRun) settlePlacementWithPending(it organize.Item, failSig integrityFailureSig, size, mtime int64, out organize.Outcome, prepared intake.Entry) {
	switch out.Status {
	case organize.ExecPlaced:
		r.settlePlaced(it, failSig, size, mtime, out, prepared)
	case organize.ExecFailed:
		// 明确失败且未产生新目标：丢弃 begin 记录，避免重启时被误恢复成待核对。
		r.discardPending(prepared.ID)
		r.recordFail(it.Src, failSig, filepath.Base(it.Src)+"："+out.Note, true)
		store.Logf("WARN", fmt.Sprintf("Auto import: %s failed: %s", filepath.Base(it.Src), out.Note))
	case organize.ExecUnknown:
		detail := filepath.Base(it.Src) + "：" + out.Note
		if out.TargetMayBeNew && r.led != nil {
			if uerr := r.recordUnresolved(it, size, mtime, out, prepared); uerr != nil {
				detail += "；待核对记录保存失败：" + uerr.Error()
				store.Logf("WARN", "Auto import: failed to record the unresolved intake: "+uerr.Error())
			} else {
				r.commitPending(prepared.ID)
			}
		} else {
			r.discardPending(prepared.ID)
		}
		r.recordFail(it.Src, failSig, detail, true)
		store.Logf("WARN", fmt.Sprintf("Auto import: %s needs manual verification: %s", filepath.Base(it.Src), out.Note))
	default:
		r.discardPending(prepared.ID)
		r.skipped++
	}
}

func (r *autoIngestRun) discardPending(id string) {
	if id == "" || r.led == nil {
		return
	}
	if err := r.led.DiscardPending(id); err != nil {
		store.Logf("WARN", "Auto import: failed to discard the intake intent journal: "+err.Error())
	}
}

func (r *autoIngestRun) commitPending(id string) {
	if id == "" || r.led == nil {
		return
	}
	if err := r.led.CommitPending([]string{id}); err != nil {
		// 账本已经落盘，清理日志失败最多让下次打开时按 ID 去重，不影响本次结果。
		store.Logf("WARN", "Auto import: failed to clear the intake intent journal: "+err.Error())
	}
}

// settlePlaced 处理落位成功后的补扫登记、账本写入与旧记录作废。
// 文件已经实际移动/覆盖，账本记录必须保留用于撤销与防重放，不能因 lease 失效
// 回滚；下一项开始前 collectLoop/placeOne 会按 lease 检查停止继续搬运。
func (r *autoIngestRun) settlePlaced(it organize.Item, failSig integrityFailureSig, size, mtime int64, out organize.Outcome, prepared intake.Entry) {
	if d := filepath.Dir(out.Item.Dst); d != "" && d != "." {
		if r.rescanDirs == nil {
			r.rescanDirs = map[string]bool{}
		}
		r.rescanDirs[filepath.Clean(d)] = true
	}
	// 已经成功落位，旧的失败记录不再有意义。
	autoIngestNotifiedFailures.Delete(it.Src)
	note, noteParts := autoIngestPlacedNote(out)
	entry := prepared
	entry.Source = intake.SourceAuto
	entry.Src = it.Src
	entry.Dst = it.Dst
	entry.Size = size
	entry.MTime = mtime
	entry.Status = intake.StatusPlaced
	entry.Sidecars = out.Sidecars
	entry.Note = note
	entry.NoteParts = noteParts
	// 落位成功后立即记录目标指纹与内容哈希：哈希优先复用执行器复制时流式计算
	// 的结果，不再对目标文件整首重读；只有注入执行器未带哈希的兼容路径才回退。
	dstSize, dstMTime := size, mtime
	hash := out.Hash
	if dst := out.Item.Dst; dst != "" {
		if st, serr := os.Stat(dst); serr == nil && !st.IsDir() {
			dstSize, dstMTime = st.Size(), st.ModTime().UnixNano()
			if hash == "" {
				if h, herr := intake.HashFile(dst); herr == nil {
					hash = h
				}
			}
		}
	}
	entry.DstSize, entry.DstMTime = dstSize, dstMTime
	if hash == "" {
		// 无法读取目标内容指纹时不能落一条没有哈希的 placed 记录，否则同大小替换
		// 就能绕过撤销校验；文件已实际落位，只能登记为待人工核对并保留预写日志
		// 一致收口，不把这条算作自动入库成功。
		hashMsg := "自动入库：文件已落位，但无法读取内容指纹，待人工核对"
		entry.Status = intake.StatusUnknown
		entry.Note = hashMsg
		entry.NoteParts = []intake.NotePart{{Text: "文件已落位，但无法读取内容指纹，待人工核对", Code: "intake_note_organize_unknown"}}
		if _, uerr := r.led.RecordUnresolved(entry, true); uerr != nil {
			r.recordFail(it.Src, failSig, filepath.Base(it.Src)+"：已落位但无法读取内容指纹且待核对记录保存失败："+uerr.Error(), true)
			return
		}
		r.commitPending(entry.ID)
		r.recordFail(it.Src, failSig, filepath.Base(it.Src)+"："+hashMsg, true)
		store.Logf("WARN", fmt.Sprintf("Auto import: %s placed but content fingerprint is unavailable; left for manual verification", filepath.Base(it.Src)))
		return
	}
	entry.Hash, entry.DstHash = hash, hash
	if entry.ID != "" {
		// 把随行文件与内容指纹先补进预写日志，崩溃恢复出的待核对条目也能直接撤销。
		// 写失败只告警：文件已落位，仍继续写正式账本。
		if serr := r.led.MarkPendingPlaced(entry.ID, out.Sidecars, hash); serr != nil {
			store.Logf("WARN", "Auto import: failed to update the intake intent journal after placement (continuing with ledger write): "+serr.Error())
		}
	}
	// 覆盖入库的旧记录作废与新增记录在同一次落盘里原子完成；失败时
	// AddManyWithSupersede 保留内存 unknown + 旧记录 superseded 的互斥视图。
	saved, err := r.led.AddManyWithSupersede([]intake.Entry{entry}, []bool{organizeOverwrite(it)})
	if err != nil {
		// 文件虽然已经搬进曲库，但账本没记上：不能报成「已入库」的成功，
		// 必须计入失败并在通知/状态里说明，提醒用户检查数据目录写权限。
		// 预写日志保留不清理，下次打开账本会恢复为待核对。
		store.Logf("WARN", "Auto import: failed to record the intake (file already placed): "+err.Error())
		r.recordFail(it.Src, failSig, filepath.Base(it.Src)+"：已落位但写入入库记录失败："+err.Error(), true)
		return
	}
	commitID := entry.ID
	if len(saved) > 0 && saved[0].ID != "" {
		commitID = saved[0].ID
	}
	r.commitPending(commitID)
	if len(out.Notes) > 0 {
		store.Logf("WARN", fmt.Sprintf("Auto import: %s placed with warnings: %s", filepath.Base(it.Src), out.Note))
	}
	r.placed++
}

// autoIngestPlacedNote 把落位成功后的执行说明一并存入账本，避免租约回收后
// 跳过随行文件/删源的提示只留在日志里，撤销/明细页看不到。
func autoIngestPlacedNote(out organize.Outcome) (string, []intake.NotePart) {
	parts := []intake.NotePart{{Text: "自动入库", Code: "intake_note_auto"}}
	note := "自动入库"
	if len(out.Notes) > 0 {
		if out.Note != "" {
			note = "自动入库；" + out.Note
		}
		for _, n := range out.Notes {
			parts = append(parts, intake.NotePart{Text: n.Text, Code: n.Code, Params: n.Params})
		}
	} else if out.Note != "" {
		note = "自动入库；" + out.Note
	}
	return note, parts
}

// recordUnresolved 把自动入库「目标可能已是新文件但结果不明」的条目登记为
// 待核对记录，并原子作废旧同目标记录，避免旧记录仍可撤销误搬新文件。
func (r *autoIngestRun) recordUnresolved(it organize.Item, size, mtime int64, out organize.Outcome, prepared intake.Entry) error {
	note := out.Note
	if note == "" {
		note = "自动入库结果不明，待人工核对"
	}
	entry := prepared
	entry.Source = intake.SourceAuto
	entry.Src = it.Src
	entry.Dst = it.Dst
	entry.Size = size
	entry.MTime = mtime
	entry.Sidecars = out.Sidecars
	entry.Note = note
	entry.NoteParts = nil
	if hash := organizeResolvedIntakeHash(it.Dst, out.Hash); hash != "" {
		entry.Hash, entry.DstHash = hash, hash
	}
	if len(out.Notes) > 0 {
		for _, n := range out.Notes {
			entry.NoteParts = append(entry.NoteParts, intake.NotePart{Text: n.Text, Code: n.Code, Params: n.Params})
		}
	} else {
		entry.NoteParts = []intake.NotePart{{Text: note, Code: "intake_note_organize_unknown"}}
	}
	_, err := r.led.RecordUnresolved(entry, true)
	return err
}

// recordFail 记一次失败：失败数 +1；countNew 时按「同一文件同一签名只通知一次」
// 的规则累加 newFailed 并留下第一条原因。
func (r *autoIngestRun) recordFail(src string, sig integrityFailureSig, detail string, countNew bool) {
	r.failed++
	if !countNew || !noteIngestFailure(src, sig) {
		return
	}
	r.newFailed++
	if r.firstFail == "" {
		r.firstFail = detail
	}
}

// notify 只在真的有动作时打日志与发通知。
func (r *autoIngestRun) notify() {
	if r.placed > 0 {
		store.Logf("INFO", fmt.Sprintf("Auto import: placed %d, skipped %d, failed %d", r.placed, r.skipped, r.failed))
	}
	if r.placed > 0 || r.newFailed > 0 {
		notify.SendIngestNotification(r.placed, r.failed, r.firstFail)
	}
}

// autoIngestReverted 收集「已被用户撤销」的源路径与撤销时间。
// 文件名/修改时间没有变化时，这些文件不再自动入库：撤销是用户的明确决定。
// 被覆盖作废的记录是 StatusSuperseded，不能混进这里。
func autoIngestReverted(led *intake.Ledger) map[string]intake.SourceStamp {
	return autoIngestSourcesByStatus(led, intake.StatusReverted)
}

// autoIngestSuperseded 收集「被新入库覆盖作废」的旧源路径与作废时间。
// 这些旧文件留在待整理目录时，未变化前也不能再自动搬：否则下一轮会把新文件
// 覆盖回去，造成按分钟来回覆盖。
func autoIngestSuperseded(led *intake.Ledger) map[string]intake.SourceStamp {
	return autoIngestSourcesByStatus(led, intake.StatusSuperseded)
}

// autoIngestHandled 收集已成功入库（placed / scanned）的源路径与最近处理时间。
// 扫描会把 placed 推进为 scanned，所以两种状态都要算；账本还会持久化已归档
// 及被 maxEntries 裁掉的历史源墓碑，避免超过上限后旧源被重新自动入库。
func autoIngestHandled(led *intake.Ledger) map[string]intake.SourceStamp {
	return led.HandledSourceStamps()
}

func autoIngestSourcesByStatus(led *intake.Ledger, status string) map[string]intake.SourceStamp {
	out := map[string]intake.SourceStamp{}
	for _, e := range led.List(0, "", "") {
		if e.Status != status || strings.TrimSpace(e.Src) == "" {
			continue
		}
		k := intake.SourceKey(e.Src)
		cur, ok := out[k]
		hasSig := e.Size > 0 || e.MTime != 0
		curHasSig := cur.Size > 0 || cur.MTime != 0
		if !ok || e.At > cur.At || (e.At == cur.At && !curHasSig && hasSig) {
			out[k] = intake.SourceStamp{At: e.At, Size: e.Size, MTime: e.MTime}
		}
	}
	return out
}

// autoIngestWasReverted 判断文件是否仍与撤销/作废/已处理时是同一份。
// 优先比较账本保存的 Size+MTime 指纹：同名替换文件即使保留旧 mtime 或同秒改动，
// 也能被放行重新入库；旧账本/墓碑没有指纹时回退到原来的秒级 mtime <= At 判定。
func autoIngestWasReverted(src string, reverted map[string]intake.SourceStamp) bool {
	if len(reverted) == 0 || src == "" {
		return false
	}
	stamp, ok := reverted[intake.SourceKey(src)]
	if !ok {
		return false
	}
	st, err := os.Stat(src)
	if err != nil {
		return false
	}
	if stamp.MTime != 0 {
		return st.Size() == stamp.Size && st.ModTime().UnixNano() == stamp.MTime
	}
	if stamp.Size > 0 {
		// 更早的账本只存了大小、没有 mtime：大小不同直接放行；大小相同且
		// 不晚于处理时间仍按原记录跳过，mtime 更新则视为新文件。
		return st.Size() == stamp.Size && st.ModTime().Unix() <= stamp.At
	}
	return st.ModTime().Unix() <= stamp.At
}

// autoIngestReady 只放行「无阻塞、无冲突、来源文件已经写完」的条目。
// 标签缺标题/专辑/艺人会被规划层标成 Blocked，这里自然不进库。
func autoIngestReady(it organize.Item, delay time.Duration) bool {
	conflictAllowed := organizeOverwrite(it)
	if it.Blocked || (it.Conflict != "" && !conflictAllowed) || it.Dst == "" || it.Src == "" {
		return false
	}
	st, err := os.Stat(it.Src)
	if err != nil || st.IsDir() || st.Size() == 0 {
		return false
	}
	if delay > 0 && time.Since(st.ModTime()) < delay {
		return false
	}
	return true
}
