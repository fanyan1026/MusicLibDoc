package jobs

// 「已经自己搬过文件」的接口登记的补扫队列：接口不能直接起扫描任务，否则会和
// 实时会话重复扫，也会在测试里留下后台遍历、把临时目录清不干净。

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/notify"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
	"github.com/fanyan1026/MusicLibDoc/internal/tracksig"
)

var (
	rescanMu      sync.Mutex
	rescanPending = map[string]bool{}
	rescanLoopMu  sync.Mutex
	rescanRunning bool
	rescanDone    chan struct{}

	// 持久化补扫目录只在进程内首次拉起补扫循环时合并一次。监听停止再启动
	// 沿用内存队列即可，重复读盘会把旧提示目录再次并入，产生多余增量扫描。
	rescanPersistLoadMu sync.Mutex
	rescanPersistLoaded bool

	// 实时监控自动刮削的待处理曲目：某一批失败/超时时，本批及后续批次不能直接丢弃，
	// 留给下一次监控事件或重扫触发时继续处理。
	watchAutoPendingMu sync.Mutex
	watchAutoPending   []string

	// busy 期间收到的事件先入 pending 并由单一定时器兜底重试：不能因为
	// 当前自动刮削任务占槽就丢事件，也不能等“下一条事件”才重新 arm。
	watchAutoRetryMu    sync.Mutex
	watchAutoRetryTimer *time.Timer
	watchAutoRetryDelay = 30 * time.Second
)

func enqueueWatchAutoPending(ids []string) {
	if len(ids) == 0 {
		return
	}
	watchAutoPendingMu.Lock()
	defer watchAutoPendingMu.Unlock()
	seen := make(map[string]bool, len(watchAutoPending)+len(ids))
	for _, id := range watchAutoPending {
		seen[id] = true
	}
	for _, id := range ids {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		watchAutoPending = append(watchAutoPending, id)
	}
}

func takeWatchAutoPending() []string {
	watchAutoPendingMu.Lock()
	defer watchAutoPendingMu.Unlock()
	if len(watchAutoPending) == 0 {
		return nil
	}
	out := watchAutoPending
	watchAutoPending = nil
	return out
}

func mergeWatchAutoIDs(groups ...[]string) []string {
	seen := map[string]bool{}
	var out []string
	for _, group := range groups {
		for _, id := range group {
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func sortedUniqueDirs(dirs []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(dirs))
	for _, d := range dirs {
		if d == "" {
			continue
		}
		d = filepath.Clean(d)
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	sort.Strings(out)
	return out
}

// RequestRescan 登记「这些目录需要补一次增量扫描」。手动入库、撤销入库这类
// 由接口自己移动文件的操作调用它：实时监控管不到远程挂载，也可能被用户关掉，
// 只靠 inotify 会让曲库停在旧状态。常驻循环每 5 秒取走一次。
func RequestRescan(dirs ...string) {
	rescanMu.Lock()
	for _, d := range dirs {
		d = strings.TrimSpace(d)
		if d != "" {
			rescanPending[filepath.Clean(d)] = true
		}
	}
	rescanMu.Unlock()
}

func takeRescanDirs() []string {
	rescanMu.Lock()
	defer rescanMu.Unlock()
	if len(rescanPending) == 0 {
		return nil
	}
	out := make([]string, 0, len(rescanPending))
	for d := range rescanPending {
		out = append(out, d)
		delete(rescanPending, d)
	}
	sort.Strings(out)
	return out
}

func requeueRescan(dirs []string) {
	rescanMu.Lock()
	for _, d := range dirs {
		rescanPending[d] = true
	}
	rescanMu.Unlock()
}

// ensurePersistedRescanLoaded 保证磁盘上的待补扫提示在进程内只合并一次；
// 监听重启时由内存队列继续承接，不重复读盘。
func ensurePersistedRescanLoaded() {
	rescanPersistLoadMu.Lock()
	if rescanPersistLoaded {
		rescanPersistLoadMu.Unlock()
		return
	}
	rescanPersistLoaded = true
	rescanPersistLoadMu.Unlock()
	loadPersistedRescanDirs()
}

// loadPersistedRescanDirs 在进程启动时合并上次优雅关闭留下的待补扫目录。
// 文件只是提示，缺失/损坏不影响监听与手动扫描。
func loadPersistedRescanDirs() {
	dirs := store.LoadRescanPendingDirs()
	if len(dirs) == 0 {
		return
	}
	rescanMu.Lock()
	for _, d := range dirs {
		d = strings.TrimSpace(d)
		if d != "" {
			rescanPending[filepath.Clean(d)] = true
		}
	}
	rescanMu.Unlock()
}

// PersistRescanPending 把当前尚未消费的补扫目录原子落盘，供下次启动恢复。
// 优雅关闭在后台循环停止后调用：即使本轮补扫循环已随 ctx 取消而退出，
// 已落位文件的目录也不会随进程退出丢失。
func PersistRescanPending() error {
	rescanMu.Lock()
	dirs := make([]string, 0, len(rescanPending))
	for d := range rescanPending {
		dirs = append(dirs, d)
	}
	rescanMu.Unlock()
	sort.Strings(dirs)
	return store.SaveRescanPendingDirs(dirs)
}

// startRescanLoop 由 StartMusicWatcherContext 启动补扫循环：把 RequestRescan
// 登记的目录交给增量扫描；扫描槽位被占时放回队列，下一轮（5 秒后）再试。
// ctx 取消后循环退出；监听重启时若已停止会重新拉起（持久化目录只在进程内
// 首次拉起时合并一次，重启沿用内存队列）。
// 返回本次拉起的退出通道（供监听收尾等待）；已有实例在运行时返回 nil。
func startRescanLoop(ctx context.Context, m *Manager) chan struct{} {
	if ctx == nil {
		ctx = context.Background()
	}
	rescanLoopMu.Lock()
	if rescanRunning { // 已在运行：幂等
		rescanLoopMu.Unlock()
		return nil
	}
	rescanRunning = true
	done := make(chan struct{})
	rescanDone = done
	rescanLoopMu.Unlock()
	ensurePersistedRescanLoaded() // 进程内只读盘一次，重启沿用内存队列
	go func() {
		defer func() {
			rescanLoopMu.Lock()
			if rescanDone == done {
				rescanRunning = false
				rescanDone = nil
			}
			rescanLoopMu.Unlock()
			close(done)
		}()
		// 继续直接用传入的 ctx（挂 watcher runCtx 下），取消由监听 ctx 传播。
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			if ctx.Err() != nil {
				return
			}
			// 单轮兜底：一次 panic 只该丢这一轮，循环必须活着，
			// 否则搬过文件的目录再也不会有增量补扫。
			func() {
				defer store.RecoverLog("重扫循环", nil)
				dirs := takeRescanDirs()
				if len(dirs) == 0 {
					return
				}
				if ctx.Err() != nil {
					requeueRescan(dirs)
					return
				}
				if m.startWatchScan(dirs) == nil {
					requeueRescan(dirs)
				}
			}()
		}
	}()
	return done
}

// beginStopRescanLoop 返回补扫循环退出通道，供停服限时等待；取消本身由
// 监听 ctx 的取消触发（StopBackgroundContext 已先 beginStopMusicWatcher）。
func beginStopRescanLoop() chan struct{} {
	rescanLoopMu.Lock()
	defer rescanLoopMu.Unlock()
	return rescanDone
}

// mergeWatchScanTracks 在写锁内按当前曲库合并本次扫描到的曲目，不改动 tracks。
// 只返回真正需要落库的条目：和锁内当前值完全一致的曲目（绝大多数是签名未变、
// 原样复用的）不写，避免监听扫描一次事件就把整根曲目 upsert 一遍。
// 扫描内部字段 reused 必须先摘掉再比较/落库，与全库扫描 changeScanTracks 同口径。
func mergeWatchScanTracks(cur, prev, next []model.Track) []model.Track {
	prevBy := trackIndex(prev)
	curBy := trackIndex(cur)
	merged := make([]model.Track, 0, len(next))
	for _, rec := range next {
		base := trackRef(prevBy, rec.ID)
		c, hasCur := curBy[rec.ID]
		var cur *model.Track
		if hasCur {
			cur = &c
		}
		out := withoutScanMark(library.MergeTrackSave(base, rec, cur))
		if hasCur && reflect.DeepEqual(c, out) {
			continue
		}
		merged = append(merged, out)
	}
	return merged
}

func trackRef(tracks map[string]model.Track, id string) *model.Track {
	t, ok := tracks[id]
	if !ok {
		return nil
	}
	return &t
}

func recordIntakeOnScan(prevTracks, next []model.Track, carried map[string]string, logf func(level, msg string)) {
	if logf == nil {
		logf = store.Logf
	}
	led, err := intake.Default()
	if err != nil {
		return
	}
	prevBy := trackIndex(prevTracks)
	pending := make([]intake.Entry, 0, len(next))
	for _, t := range next {
		if _, had := prevBy[t.ID]; had {
			continue
		}
		if _, moved := carried[t.ID]; moved {
			continue
		}
		p := t.Path
		if p == "" {
			continue
		}
		if intakesDonor(led, p) {
			continue
		}
		pending = append(pending, intake.Entry{
			Source: intake.SourceManual, Src: p, Dst: p,
			Size: t.Size, Status: intake.StatusScanned,
		})
	}
	if _, err := led.AddMany(pending); err != nil {
		logf("WARN", "Failed to record scanned tracks in the intake ledger: "+err.Error())
	}
	advancePlacedIntake(led, next, logf)
}

func advancePlacedIntake(led *intake.Ledger, tmap []model.Track, logf func(level, msg string)) {
	if logf == nil {
		logf = store.Logf
	}
	if len(tmap) == 0 {
		return
	}
	paths := make(map[string]bool, len(tmap))
	for _, t := range tmap {
		if t.Path != "" {
			paths[t.Path] = true
		}
	}
	ids := make([]string, 0, 300)
	for _, e := range led.List(0, "", intake.StatusPlaced) {
		if paths[e.Dst] {
			ids = append(ids, e.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	if _, serr := led.UpdateCheckedManyParts(ids, intake.StatusPlaced, intake.StatusScanned, "已入库",
		[]intake.NotePart{{Text: "已入库", Code: "intake_note_checked"}}); serr != nil {
		logf("WARN", "Failed to advance the intake ledger after scan: "+serr.Error())
	}
}

// intakesDonor 若该路径已有整理任务留下的记录就直接返回 true（不再重复记）；
// placed -> scanned 统一交给后面的 advancePlacedIntake 批量推进。

func triggerWatchAutoScrape(m *Manager, tmap []model.Track) {
	snap := store.LoadConfigSnapshot()
	if snap == nil || !snap.AutoScrape.Enabled {
		return
	}
	ids := collectWatchAutoIDs(tmap)
	if !AutoScrapeBusy.CompareAndSwap(false, true) {
		// 有任务在跑：本批事件先并入 pending，不直接丢弃；同时 arm 重试定时器，
		// 即使之后没有任何新文件事件，定时器也会在占槽结束后取走 pending。
		enqueueWatchAutoPending(ids)
		scheduleWatchAutoRetry(m)
		return
	}
	go runWatchAutoScrape(m, snap, ids)
}

func hasWatchAutoPending() bool {
	watchAutoPendingMu.Lock()
	defer watchAutoPendingMu.Unlock()
	return len(watchAutoPending) > 0
}

// scheduleWatchAutoRetry 保证同一时刻最多只有一个重试定时器；重复调用幂等。
func scheduleWatchAutoRetry(m *Manager) {
	watchAutoRetryMu.Lock()
	defer watchAutoRetryMu.Unlock()
	if watchAutoRetryTimer != nil {
		return
	}
	delay := watchAutoRetryDelay
	if delay <= 0 {
		delay = time.Second
	}
	watchAutoRetryTimer = time.AfterFunc(delay, func() {
		watchAutoRetryMu.Lock()
		watchAutoRetryTimer = nil
		watchAutoRetryMu.Unlock()
		retryWatchAutoPending(m)
	})
}

// stopWatchAutoRetryTimer 停止待触发的重试定时器（测试清理用）。
func stopWatchAutoRetryTimer() {
	watchAutoRetryMu.Lock()
	if watchAutoRetryTimer != nil {
		watchAutoRetryTimer.Stop()
		watchAutoRetryTimer = nil
	}
	watchAutoRetryMu.Unlock()
}

// retryWatchAutoPending 由重试定时器调用：有 pending 且槽位空闲时重新起一轮；
// 槽位仍忙或配置暂不可读时重新 arm，配置关闭则清空 pending，避免永久残留。
func retryWatchAutoPending(m *Manager) {
	if !hasWatchAutoPending() {
		return
	}
	snap := store.LoadConfigSnapshot()
	if snap == nil {
		scheduleWatchAutoRetry(m)
		return
	}
	if !snap.AutoScrape.Enabled {
		_ = takeWatchAutoPending()
		return
	}
	if !AutoScrapeBusy.CompareAndSwap(false, true) {
		scheduleWatchAutoRetry(m)
		return
	}
	go runWatchAutoScrape(m, snap, nil)
}

func collectWatchAutoIDs(tmap []model.Track) []string {
	ids := []string{}
	for _, t := range tmap {
		sig := t.Sig
		seen := t.AutoSig
		if autoSigMatches(seen, sig) {
			continue
		}
		if AutoNeedsAction(t) {
			ids = append(ids, t.ID)
		}
	}
	return ids
}

// normalizeAutoSig 把签名转成存库用的稳定键，保证内存 int64 与数据库读回
// float64 写出的 auto_sig/auto_try_sig 完全一致。
func normalizeAutoSig(sig interface{}) string {
	return tracksig.SigKey(sig)
}

// autoSigMatches 判断已存的自动刮削基线是否对应当前签名。新数据按规范 JSON
// 键写入；旧版本已存的 fmt 文本也认（含 int64/float64 不同数字渲染），升级后
// 不会让整库基线一次性失配。
func autoSigMatches(stored string, sig interface{}) bool {
	return tracksig.SigMatchesStored(stored, sig)
}

// watchAutoNotice 把一次实时监控事件的所有批次汇总成一条任务通知：
// 每批任务都带 SuppressNotify，避免超过 max_batch 时一次事件连发多封邮件。
type watchAutoNotice struct {
	m      *Manager
	total  int
	status string
	err    string
	views  []model.JobSnapshot
}

func newWatchAutoNotice(m *Manager, total int) *watchAutoNotice {
	return &watchAutoNotice{m: m, total: total, status: "done"}
}

func (n *watchAutoNotice) record(view model.JobSnapshot, status string) {
	n.views = append(n.views, view)
	if status != "" && status != "done" {
		n.status = status
	}
}

func (n *watchAutoNotice) recordFailure(view model.JobSnapshot, status, reason string) {
	n.record(view, status)
	if n.err == "" {
		n.err = reason
	}
}

func (n *watchAutoNotice) markIncomplete() {
	if n.status == "done" {
		n.status = "error"
	}
	if n.err == "" {
		n.err = "实时监控自动刮削未能启动下一批任务"
	}
}

func (n *watchAutoNotice) send() {
	// 没有任何批次但已经标记失败（首批 StartAuto 没起来）也必须通知：
	// 此时 views 为空，但 status/err 里带着失败原因。
	if len(n.views) == 0 && n.status == "done" && n.err == "" {
		return
	}
	out := combineWatchAutoNotice(n.views, n.total, n.status)
	if out.Summary.Error == "" {
		out.Summary.Error = n.err
	}
	n.m.sendJobNotification(out)
}

func combineWatchAutoNotice(views []model.JobSnapshot, total int, status string) *notify.JobNotice {
	if status == "" {
		status = "done"
	}
	out := &notify.JobNotice{
		Status: status, Kind: "auto",
		Title: fmt.Sprintf("自动刮削（实时监控 %d 首）", total),
	}
	out.Summary.Scope = fmt.Sprintf("选中 %d 首", total)
	for _, v := range views {
		n := jobNoticeFromSnapshot(v)
		mergeJobSummary(&out.Summary, &n.Summary)
	}
	return out
}

func mergeJobSummary(dst, src *notify.JobSummary) {
	dst.DryRun = dst.DryRun || src.DryRun
	dst.Downloaded += src.Downloaded
	dst.AxisDownloaded += src.AxisDownloaded
	dst.Fixed += src.Fixed
	dst.Formatted += src.Formatted
	dst.Tagged += src.Tagged
	dst.Covers += src.Covers
	dst.AlbumResolved += src.AlbumResolved
	dst.AlbumFailed += src.AlbumFailed
	dst.SaveFailed += src.SaveFailed
	dst.DownloadFailed += src.DownloadFailed
	dst.FailedCount += src.FailedCount
	if dst.FirstFailureReason == "" {
		dst.FirstFailureReason = src.FirstFailureReason
	}
	if dst.Error == "" {
		dst.Error = src.Error
	}
}

func runWatchAutoScrape(m *Manager, snap *store.Config, ids []string) {
	defer store.RecoverLog("自动刮削", nil)
	defer func() {
		AutoScrapeBusy.Store(false)
		// 运行期间新到的事件/失败回填的 pending 不依赖下一条文件事件，
		// 释放槽位后立即 arm 定时器兜底取走。
		if hasWatchAutoPending() {
			scheduleWatchAutoRetry(m)
		}
	}()
	ids = mergeWatchAutoIDs(takeWatchAutoPending(), ids)
	if len(ids) == 0 {
		return
	}
	batch := autoScrapeBatchSize(snap)
	notice := newWatchAutoNotice(m, len(ids))
	defer notice.send()
	for start := 0; start < len(ids); start += batch {
		end := start + batch
		if end > len(ids) {
			end = len(ids)
		}
		if !runWatchAutoBatch(m, snap, ids[start:end], notice) {
			// 本批失败或超时后，本批与后续批次都还没完成，放回待处理队列，
			// 不能因为一次失败把剩余待刮削曲目静默丢掉。
			enqueueWatchAutoPending(ids[start:])
			return
		}
	}
}

func runWatchAutoBatch(m *Manager, snap *store.Config, part []string, notice *watchAutoNotice) bool {
	title := fmt.Sprintf("自动刮削（实时监控 %d 首）", len(part))
	autoJob := m.StartAuto(AutoRequest{
		IDs: part, Download: boolRef(true), LocalFix: boolRef(true),
		AlbumMatch: boolRef(true), Instrumental: boolRef(true),
		TagFix: boolRef(snap.TagWrite), FillMeta: boolRef(true),
		Title: title, TitleCode: "watch_auto_scrape_job",
		TitleParams: autoTitleParams(model.NoteParams{"n": len(part)}), SuppressNotify: true,
	}, title)
	if autoJob == nil {
		notice.markIncomplete()
		setAutoScrapeState("error", notice.err, autoStatePart("auto_watch_start_failed", notice.err, nil))
		return false
	}
	// autoJob 由参数 m 创建/持有；必须用同一个 m 等超时，不能走 waitJob(Default,...)：
	// 生产用独立的 jobs.NewManager()，排队任务超时时 Default.DropQueued 删不到 m 的队列。
	_, timedOut := waitJobOutcome(m, autoJob, autoScrapeCycleWait)
	if timedOut {
		msg := fmt.Sprintf("实时监控刮削超过 %d 小时没有完成，已终止", int(autoScrapeCycleWait/time.Hour))
		notice.recordFailure(autoJob.Snapshot(), "error", msg)
		setAutoScrapeState("error", msg, autoStatePart("auto_watch_timeout", msg, model.NoteParams{"hours": int(autoScrapeCycleWait / time.Hour)}))
		return false
	}
	if ok, reason := settleWatchAutoScrape(autoJob, part); !ok {
		view := autoJob.Snapshot()
		status := view.Status
		if status == "done" {
			status = "error"
		}
		notice.recordFailure(view, status, reason)
		return false
	}
	notice.record(autoJob.Snapshot(), "done")
	return true
}

func settleWatchAutoScrape(autoJob *Job, ids []string) (bool, string) {
	view := autoJob.Snapshot()
	st := view.Status
	if st != "done" {
		msg, part := jobStopSummary("auto_watch", "实时监控自动刮削", view)
		setAutoScrapeState(st, msg, part)
		return false, msg
	}
	if saveFailed := autoSaveFailedCount(view); saveFailed > 0 {
		msg := fmt.Sprintf("实时监控刮削曲库保存失败 %d 首，本轮不记账，下一轮重试", saveFailed)
		setAutoScrapeState("error", msg, autoStatePart("auto_watch_save_failed", msg, model.NoteParams{"n": saveFailed}))
		return false, msg
	}
	if err := markAutoResult(completedAutoIDs(autoJob, ids)); err != nil {
		msg := "实时监控刮削结果保存失败：" + err.Error()
		setAutoScrapeState("error", msg, autoStatePart("auto_watch_result_save_failed", msg, nil))
		return false, msg
	}
	setAutoScrapeState(st, "实时监控自动刮削完成")
	return true, ""
}

func jobStopMessage(prefix string, view model.JobSnapshot) string {
	if view.Status == "cancelled" {
		return prefix + "已取消"
	}
	if reason := core.Str(view.Summary["error"]); reason != "" {
		return prefix + "失败：" + reason
	}
	if view.Message != "" {
		return prefix + "失败：" + view.Message
	}
	return prefix + "失败"
}

// jobStopSummary 返回终止文案及对应的结构化摘要段，供前端按 code 本地化；
// 失败与取消分开给码，避免英文界面回退到中文 last_summary。
func jobStopSummary(codePrefix, prefix string, view model.JobSnapshot) (string, autoscrapePart) {
	msg := jobStopMessage(prefix, view)
	code := codePrefix + "_failed"
	if view.Status == "cancelled" {
		code = codePrefix + "_cancelled"
	}
	return msg, autoStatePart(code, msg, nil)
}

// waitJobOutcome 区分「任务正常完成」「任务失败/取消」与「等待超时」。
// waitJobWithManager 的 bool 返回值无法区分后两者，自动刮削流程必须分开处理，
// 否则几秒内正常报错/取消的任务会被误记成超时。
func waitJobOutcome(m *Manager, j *Job, timeout time.Duration) (done, timedOut bool) {
	if j == nil {
		return true, false
	}
	deadline := time.Now().Add(timeout)
	interval := waitJobInitialInterval
	for {
		switch j.GetStatus() {
		case "done":
			return true, false
		case "error", "cancelled":
			return false, false
		}
		remain := time.Until(deadline)
		if remain <= 0 {
			break
		}
		if interval > remain {
			interval = remain
		}
		time.Sleep(interval)
		if interval < waitJobMaxInterval {
			interval *= 2
			if interval > waitJobMaxInterval {
				interval = waitJobMaxInterval
			}
		}
	}
	// 超时不能只 return，也不能立刻 finish：任务可能仍卡在 SMB/NFS 的
	// Read 里，旧 goroutine 没退出就释放槽位，下一轮扫描/自动任务会和它
	// 并发写同一批文件。这里标记僵尸并中断在途请求，槽位保留到原 goroutine
	// 真正 defer finish 为止；调用方拿到 timedOut 后跳过本轮。
	m.markZombie(j, "任务超过 "+timeout.String()+" 没有完成，已标记取消并等待原任务退出")
	return false, true
}
