package jobs

// 扫描任务的启动与进度回报。
import (
	"errors"
	"fmt"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/coverlib"
	"github.com/fanyan1026/MusicLibDoc/internal/jobruntime"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/storage"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// jobConfig 返回本次任务使用的类型化配置快照与带任务取消上下文的
// provider 运行时。
func jobConfig(j *Job) (*store.Config, *provider.Runtime) {
	return jobConfigFromSnapshot(j, store.LoadConfigSnapshot())
}

// jobConfigFromSnapshot 与 jobConfig 相同，但复用调用方已读取的同一份配置
// 快照，避免任务内各阶段看到不同版本的配置。
func jobConfigFromSnapshot(j *Job, snap *store.Config) (*store.Config, *provider.Runtime) {
	rt := provider.NewRuntime(snap)
	if j != nil {
		rt = rt.WithContext(j.Context())
	}
	return snap, rt
}

// 共享扫描槽位统一由 jobruntime.Slot 持有（见 jobs_slot_lease.go）。
// 原先 /api/scan 先 activeByKind 再 StartScan，两个并发请求可以同时通过检查；
// 现在 startScan 先原子尝试占用带 token 的扫描槽位，抢不到直接返回 nil，
// 保证同一时刻只有一个扫描任务（包括排队中的扫描）占用队列。

// AutoJobBusy 保证同一时刻只有一个全自动任务。全自动也会占扫描槽位，
// 因此它与扫描、其它全自动任务互斥，避免并行扫描/并行写同一批 .lrc。
var AutoJobBusy = jobruntime.NewSlot("auto")

// DownloadJobBusy 保证同一时刻只有一个下载任务。多个下载任务并发命中同一
// 曲目会重复检索/写盘，后完成者可能用低分候选覆盖刚写入的歌词；该槽位独立于
// 扫描/全自动，不会阻塞队列中其他类型的任务。
var DownloadJobBusy = jobruntime.NewSlot("download")

// FixJobBusy 是修复槽位的命名 Lease 入口（保留旧变量名与 Load/Store 兼容查询）；
// 同一时刻只有一个修复任务持有带 token 的租约，迟到释放不会清掉后来者的槽位。
var FixJobBusy = jobruntime.NewSlot("fix")

// scanRunBeforeCommitHook 仅供测试在扫描写库前注入并发写入；生产保持 nil。
var scanRunBeforeCommitHook func()

func (m *Manager) StartScan(full bool, title string, bi string) *Job {
	return m.startScanWithHook(full, title, bi, nil)
}

// StartScanWithForce 与 StartScan 相同，仅允许显式 force 越过“扫描结果骤降”
// 保护。force 只应由用户在确认大量文件被真实删除后传入；不能拿 full 代替：
// full 表示忽略标签缓存重读，不是同意把大部分曲库记录删掉。
func (m *Manager) StartScanWithForce(full, force bool, title string, bi string) *Job {
	return m.startScan(full, force, false, title, bi, nil)
}

// StartScanWithRecovery 额外允许用户在看过坏路径清单并二次确认后，强制用
// 不完整的全量扫描恢复损坏曲库；被中断、坏根与空曲库保护仍会拦截。
func (m *Manager) StartScanWithRecovery(full, force, forceRecovery bool, title string, bi string) *Job {
	return m.startScan(full, force, forceRecovery, title, bi, nil)
}

// startScanWithHook 保留包级入口，测试/旧调用走 Default。
func startScanWithHook(full bool, title string, bi string, hook func()) *Job {
	return Default.startScan(full, false, false, title, bi, hook)
}

// tickScanProgress 把扫描进度转成任务进度：带 code 的固定句式走 TickC，
// 逐文件进度只有文件名，走 Tick 并清掉上一轮的 message_code。
func tickScanProgress(j *Job, progress int, p scan.Progress) {
	if p.Code != "" {
		j.TickC(progress, p.Text, p.Code, p.Params)
		return
	}
	j.Tick(progress, p.Text)
}

// scanRun 是一次扫描任务的执行状态：配置、快照、扫描结果与中间统计。
type scanRun struct {
	j             *Job
	full          bool
	force         bool
	forceRecovery bool
	bi            string
	started       int64

	cfg     scan.Config
	cfgSnap *store.Config
	snap    *model.Library
	dirs    []string
	// prevTracks 是扫描前曲库里的记录；空扫描判据与保留逻辑都以它为基线。
	prevTracks []model.Track
	res        scan.ScanResult
	tracks     []model.Track
	scanned    []model.Track
	// emptyRoots 是「上次有曲目、本次扫到 0 首」的音乐根，空扫描保护与
	// 后续的旧记录保留共用同一份清单。
	emptyRoots   []string
	skippedCount int
	db           *model.Library
	added        int
	removed      int
	prepared     []model.Track
	failedCovers map[string]bool
	// committedAfterCancel 记录“写库成功后才发现取消”这一窗口，summary 必须如实说明曲库已变。
	committedAfterCancel bool
}

// startScanWithHook 与 StartScan 相同，只是在抢到扫描槽位之后、任务真正起跑
// 之前同步执行 hook。
//
// 顺序要求：先确认槽位到手（抢不到时 StartScan 返回 nil，任务根本不会跑），
// 再做不可回滚的写操作。否则槽位被别的扫描/整理/全自动占着时数据已经改了、
// 任务却没起来。hook 在任务起跑前执行，扫描自己回写的记录不会被随后清掉。
func (m *Manager) startScanWithHook(full bool, title string, bi string, hook func()) *Job {
	return m.startScan(full, false, false, title, bi, hook)
}

// startScan 抢扫描槽位并创建任务；hook 在槽位到手后、任务起跑前同步执行。
//
// 顺序要求：先确认槽位到手（抢不到时 StartScan 返回 nil，任务根本不会跑），
// 再做不可回滚的写操作。否则槽位被别的扫描/整理/全自动占着时数据已经改了、
// 任务却没起来。hook 在任务起跑前执行，扫描自己回写的记录不会被随后清掉。
func (m *Manager) startScan(full, force, forceRecovery bool, title string, bi string, hook func()) *Job {
	lease, meta, ok := reserveScanJobSlot()
	if !ok {
		return nil
	}
	if hook != nil {
		hook()
	}
	j := m.newJobEx(core.OrDefault(title, "扫描曲库"), "scan", true, func(j *Job) {
		attachScanLease(j, lease, meta)
		// 保存启动参数：快照里的 full 从这里读，「继续扫描」也必须按同一个 full 重发，
		// 否则扫描断点的指纹对不上（指纹含 full），会退化成从头扫一遍。
		j.Request = RequestParams{"full": full, "force": force, "force_recovery": forceRecovery, "bi": bi}
	})
	r := &scanRun{j: j, full: full, force: force, forceRecovery: forceRecovery, bi: bi}
	return m.SubmitTask(j, r)
}

// Run 实现 jobruntime.Task：槽位释放必须幂等，完成时为了让自动刮削
// 立刻接上会提前释放一次，defer 还会再执行。
func (r *scanRun) Run(j *Job) {
	var slotReleased atomic.Bool
	releaseSlot := func() {
		if slotReleased.CompareAndSwap(false, true) {
			j.ReleaseQueuedSlots()
		}
	}
	defer releaseSlot()
	r.execute(releaseSlot)
}

// execute 推进一次扫描：准备 → 扫描 → 三道保护 → 合并旧记录 → 写库 → 收尾。
func (r *scanRun) execute(releaseSlot func()) {
	cfgSnap := store.LoadConfigSnapshot()
	r.cfg = scan.ConfigFromSnapshot(cfgSnap)
	r.cfgSnap = cfgSnap
	// 降权盖住整次任务：扫描之后还有收尾判重和一口气写完整个曲库，
	// 那两段都是短时重活，留在正常 nice 上会和 NAS 上的下载、转码抢 CPU。
	restorePrio := scan.StartScanPriority(r.cfg)
	defer restorePrio()
	if m := core.NormalizeBiMode(r.bi); m != "std" {
		r.cfg.BiMode = m
	}
	if !r.prepareDirs() {
		return
	}
	// 快照必须保留到 commitDB 完成：合并要基于写锁内的实时曲库，同时在
	// 早期返回路径也要释放这份深拷贝。
	defer r.dropScanSnapshot()
	r.scan()
	defer r.res.ReleaseEmbeddedCovers()
	if !r.guardResult() {
		return
	}
	// 空扫描检查先于封面落盘：结果要被拦下时不能产生任何写盘副作用。
	if !r.guardEmpty(releaseSlot) {
		return
	}
	// 纯规划阶段：只复制扫描曲目切片，不落盘；骤降保护、取消检查与歌词路径
	// 预查都在此之后、封面落盘之前完成。
	r.prepared = copyScanTracks(&r.res)
	r.groupTracks()
	r.preserveSkipped()
	if !r.guardDrop(releaseSlot) {
		return
	}
	r.carryAutoState()
	recomputeScanStats(r.res.Stats, r.tracks)
	r.buildDB()
	if scanRunBeforeCommitHook != nil {
		scanRunBeforeCommitHook()
	}
	mergeFiles, ok := r.precheckCommit()
	if !ok {
		return
	}
	r.flushScanCommitCovers()
	if !r.commitPrepared(mergeFiles) {
		return
	}
	r.finishJob(releaseSlot)
}

// prepareDirs 检查音乐目录配置与可读性，并取扫描前的曲库快照。
func (r *scanRun) prepareDirs() bool {
	r.dirs = r.cfgSnap.MusicRoots()
	if len(r.dirs) == 0 {
		r.j.LogC("warn", "还没有配置音乐目录：请到「设置 → 音乐目录」添加，或在飞牛「系统设置 → 应用 → 乐库医生 → 访问权限」里授予曲库目录", "no_music_dirs")
		r.j.SetSummary(model.NoteParams{"warning": "尚未配置音乐目录"})
		r.j.SetStage("完成", "尚未配置音乐目录")
		r.j.SetStatus("done")
		return false
	}
	// 扫描只需要读：根目录读不了就中止，别等枚举到一半才发现，
	// 也避免把「临时离线」当成「曲目全被删除」。
	if err := storage.NewLibraryFS(r.dirs).CheckWithLog(false, func(msg string) { store.Logf("WARN", msg) }); err != nil {
		msg := "音乐目录不可读取，扫描已中止：" + err.Error()
		// 具体目录单独给结构化参数：detail 是中文诊断，英文界面会走兜底文案，
		// 只留 detail 的话用户看不到到底是哪个目录读不了。
		params := model.NoteParams{"roots": strings.Join(r.dirs, ", "), "detail": err.Error()}
		r.j.LogP("error", msg, "scan_roots_unreadable", params)
		r.j.SetSummary(model.NoteParams{"error": msg})
		r.j.SetStageC("失败", "音乐目录不可读取", "scan_roots_unreadable", params)
		r.j.SetStatus("error")
		return false
	}
	// 先取扫描起点（纳秒）再抓曲库快照：快照期间发生的歌词/状态编辑时间戳
	// 会严格晚于起点，合并时能识别为并发修改；同秒稍后的编辑也不会因秒级
	// 精度与起点相等而被误判为“扫描前已包含”。
	r.started = time.Now().UnixNano()
	r.snap = dbScanSnapshot()
	r.prevTracks = r.snap.TrackList()
	r.j.SetStage("扫描", "正在发现音频与歌词…")
	if r.full {
		r.j.LogC("info", "全量模式：忽略曲库缓存，逐首重新读取标签与歌词", "scan_full_mode")
	} else {
		r.j.LogC("info", "增量模式：音频与歌词都没改动的曲目沿用上次结论", "scan_incremental_mode")
	}
	return true
}

// scan 跑扫描主体，进度回调转发给任务条。
// 扫描起点已在 prepareDirs 取快照前以纳秒写入；scan 只负责遍历，不在这里
// 重设起点，避免快照到取时间之间出现漏判窗口。
func (r *scanRun) scan() {
	r.res = scan.ScanLibraryDeferred(r.cfg, r.snap, r.full, func(i, total int, p scan.Progress) {
		r.progress(i, total, p)
	}, r.j.stopRequested, r.j.Logf)
}

// progress 把扫描进度转成任务进度：带 code 的固定句式走 TickC，
// 逐文件进度只有文件名，走 Tick 并清掉上一轮的 message_code。
// 阶段消息与进度共用同一段文案：带 code 的（发现数量这类固定句式）必须走
// SetStageC，否则英文界面会回退中文。
func (r *scanRun) progress(i, total int, p scan.Progress) {
	if total > 0 {
		r.j.SetTotal(total)
	}
	if p.Code != "" {
		r.j.TickC(i, p.Text, p.Code, p.Params)
	} else {
		r.j.Tick(i, p.Text)
	}
	if i%10 != 0 {
		return
	}
	if p.Code != "" {
		r.j.SetStageC("检测", p.Text, p.Code, p.Params)
	} else {
		r.j.SetStage("检测", p.Text)
	}
}

// guardResult 处理取消与坏根：这两种结果都不能写库。
func (r *scanRun) guardResult() bool {
	if r.j.stopRequested() || r.res.Stopped {
		r.j.LogC("warn", "扫描已取消或扫描槽位租约已失效，曲库未改动", "scan_cancelled")
		r.j.SetStatus("cancelled")
		return false
	}
	// 有音乐目录不可访问时，本次结果是残缺的：绝不能用它整库替换，
	// 否则挂载点/存储池临时离线会把该目录下所有曲目从曲库删掉。
	if len(r.res.BadRoots) > 0 {
		r.j.LogP("error", "以下音乐目录不可访问，已停止，曲库未改动："+strings.Join(r.res.BadRoots, "；"),
			"scan_bad_roots", model.NoteParams{"roots": strings.Join(r.res.BadRoots, "; ")})
		r.j.SetSummary(model.NoteParams{"error": "音乐目录不可访问，曲库未改动", "bad_roots": r.res.BadRoots})
		r.j.SetStatus("error")
		return false
	}
	return true
}

// groupTracks 按 ID 收拢本次扫到的曲目，并记录别名迁移。
func (r *scanRun) groupTracks() {
	r.scanned = append([]model.Track(nil), r.prepared...)
	r.tracks = append([]model.Track(nil), r.prepared...)
	if len(r.res.AliasCarried) > 0 {
		r.j.LogP("info", fmt.Sprintf("有 %d 首曲目原先记录在旧别名路径下，已改为当前音乐目录的路径，人工标记与核对结果已保留", len(r.res.AliasCarried)),
			"scan_alias_carried", model.NoteParams{"n": len(r.res.AliasCarried)})
	}
}

// scanDropMinPrevious 是总量骤降保护生效的最小曲库规模。小曲库删几首很常见，
// 空扫描（0 首）另有 guardEmpty 兜底；从 20 首起再按比例拦截，避免为正常整理
// 制造过多阻力，同时能挡住挂载异常、排除规则误配这类大规模误删。
const scanDropMinPrevious = 20

// scanDropBlocked 判断本次扫描结果是否相对上次骤降超过一半。必须由用户显式
// force 才放行；full 只代表忽略缓存重扫，不是“同意删掉大部分曲目”。
func scanDropBlocked(previous, found int, force bool) bool {
	if force || previous < scanDropMinPrevious || found >= previous {
		return false
	}
	return found*2 < previous
}

// guardDrop 拦住“根目录仍可读，但扫描结果总量骤降”的情况。它排在
// preserveSkipped 之后、按保留不可读目录旧记录后的总数判断：只有真的会
// 丢掉超过一半曲库记录时才拦，不会和空根/跳过目录的保留逻辑冲突。
func (r *scanRun) guardDrop(releaseSlot func()) bool {
	prev, found := len(r.prevTracks), len(r.tracks)
	if !scanDropBlocked(prev, found, r.force) {
		return true
	}
	SaveScanDiag(r.j.ID, r.j.Title, r.res.SkippedDirs, r.emptyRoots, r.res.BadRoots)
	params := model.NoteParams{"previous": prev, "found": found}
	r.j.LogP("warn", fmt.Sprintf("本次扫描只找到 %d 首，曲库原有 %d 首，降幅超过 50%%。为防止误删曲库记录，本次结果未保存，曲库保持不变。请确认音乐目录挂载、目录权限与排除规则；若确实是大量删除文件，请显式使用 force 重试。", found, prev),
		"scan_drop_blocked", params)
	r.j.SetSummary(model.NoteParams{
		"warning": "扫描结果骤降：曲库未改动", "drop_blocked": true, "force_required": true,
		"found": found, "previous": prev,
		"skipped_count": len(r.res.SkippedDirs), "skipped_dirs": capSkippedDirs(r.res.SkippedDirs),
		"skipped_dirs_total": len(r.res.SkippedDirs), "empty_roots": r.emptyRoots,
	})
	r.j.EmitEvent(EventStage, "scan_drop_blocked", fmt.Sprintf("本次仅扫描到 %d 首（原有 %d 首），曲库未改动", found, prev), params)
	r.j.SetStage("完成", fmt.Sprintf("扫描结果骤降（%d/%d 首）· 曲库未改动", found, prev))
	releaseSlot()
	r.j.SetStatus("done")
	return false
}

// guardEmpty 拦住「本次一首都没扫到」的结果；返回 false 表示已结束任务。
// 空扫描保护必须排在下面所有 preserveSkippedRecords 之前，并且按「本次
// 真实扫到的曲目数」判断：保留逻辑会把旧记录复制回 tmap，用 len(tmap)
// 判断会被旧记录掩盖，全库 0 首时保护就失效了（页面显示 0 首、曲库其实
// 原样回写，也没有任何警告）。
func (r *scanRun) guardEmpty(releaseSlot func()) bool {
	r.emptyRoots = suspiciousEmptyRoots(r.cfg, canonicalTopRoots(r.cfg, r.dirs), r.prevTracks, r.res.Tracks, r.res.BadRoots)
	if !emptyScanBlocked(len(r.res.Tracks), len(r.prevTracks)) {
		return true
	}
	// 空扫描也可能伴随大量跳过目录（整根不可读），完整清单同样要留存。
	SaveScanDiag(r.j.ID, r.j.Title, r.res.SkippedDirs, r.emptyRoots, r.res.BadRoots)
	r.j.LogP("warn", fmt.Sprintf("没有发现音频文件（曲库原有 %d 首）。为避免误清空曲库，本次结果未保存，曲库保持不变。请确认音乐目录路径是否正确、目录里是否真的有音乐文件、排除规则是否过严。", len(r.prevTracks)),
		"scan_no_audio_prev", model.NoteParams{"prev": len(r.prevTracks)})
	r.j.SetSummary(model.NoteParams{
		"warning": "未发现音频文件：曲库未改动", "found": 0, "previous": len(r.prevTracks),
		"empty_roots": r.emptyRoots,
		// 空扫描最常见的原因就是整根不可读，跳过清单必须一起给出来，
		// 否则前端没有「下载完整清单」入口，刚存下的诊断反而不可达。
		"skipped_count": len(r.res.SkippedDirs), "skipped_dirs": capSkippedDirs(r.res.SkippedDirs),
		"skipped_dirs_total": len(r.res.SkippedDirs),
	})
	r.j.EmitEvent(EventStage, "scan_no_audio", "未发现音频文件：曲库未改动",
		model.NoteParams{"previous": len(r.prevTracks), "count": len(r.res.SkippedDirs)})
	r.j.SetStage("完成", "未发现音频文件 · 曲库未改动")
	releaseSlot()
	r.j.SetStatus("done")
	return false
}

// preserveSkipped 保留读不了目录与空挂载根下的旧记录，避免误删。
func (r *scanRun) preserveSkipped() {
	if len(r.res.SkippedDirs) > 0 {
		skippedProtect := append(append([]string{}, r.res.SkippedDirs...), scan.AliasRoots(r.cfg, r.res.SkippedDirs)...)
		var kept int
		r.tracks, kept = preserveSkippedRecords(r.prevTracks, r.tracks, skippedProtect)
		r.skippedCount = len(r.res.SkippedDirs)
		// 日志只打前 20 个，几千个不可读目录也不会撑爆一条日志；
		// 完整清单写进最终 summary，前端可以折叠或下载。
		skippedTop := r.res.SkippedDirs
		if len(skippedTop) > 20 {
			skippedTop = skippedTop[:20]
		}
		r.j.LogP("warn", fmt.Sprintf("有 %d 个目录读取失败，这些目录下的旧记录已保留（共 %d 首）。前 20 个：%s",
			r.skippedCount, kept, strings.Join(skippedTop, "；")),
			"scan_dirs_skipped", model.NoteParams{"count": r.skippedCount, "kept": kept, "top": strings.Join(skippedTop, "; ")})
		// 跳过目录是「本次结果可能不完整」的核心信号，单独发一条阶段事件，
		// 客户端不必再解析日志文本判断扫描是否漏了目录。
		r.j.EmitEvent(EventStage, "scan_dirs_skipped", fmt.Sprintf("有 %d 个目录读取失败，旧记录已保留", r.skippedCount),
			model.NoteParams{"count": r.skippedCount, "kept": kept})
	}
	// 空目录本身可以是正常状态，但「上次有曲目、本次整根为 0」更像 NAS
	// 挂载点后的空目录。保留该根旧记录，其它正常根仍按本次结果更新。
	if len(r.emptyRoots) > 0 {
		var kept int
		r.tracks, kept = preserveSkippedRecords(r.prevTracks, r.tracks, scan.AliasRoots(r.cfg, r.emptyRoots))
		r.j.LogP("warn", fmt.Sprintf("有 %d 个音乐根上次有曲目、本次扫到 0 首，已保留这些根下的 %d 首旧记录，防止空挂载点误删曲库：%s",
			len(r.emptyRoots), kept, strings.Join(r.emptyRoots, "；")),
			"scan_empty_roots", model.NoteParams{"count": len(r.emptyRoots), "kept": kept, "roots": strings.Join(r.emptyRoots, "; ")})
		r.j.EmitEvent(EventStage, "scan_empty_roots", fmt.Sprintf("有 %d 个音乐根上次有曲目、本次扫到 0 首", len(r.emptyRoots)),
			model.NoteParams{"count": len(r.emptyRoots), "kept": kept})
	}
}

// carryAutoState 跨扫描保留自动刮削基线：scan.ScanLibrary 每次重建曲目对象，
// 不搬这几个字段的话每次扫描都会把整库当成“新增”重新处理。
func (r *scanRun) carryAutoState() {
	r.tracks = carryAutoStateTracks(r.tracks, r.prevTracks, r.res.AliasCarried, r.res.ChangedIDs)
}

// buildDB 拼出新库：曲目、统计（含新增/删除计数）、孤儿歌词与专辑元数据。
func (r *scanRun) buildDB() {
	prevBy := trackIndex(r.prevTracks)
	nextBy := trackIndex(r.tracks)
	removed := 0
	for id := range prevBy {
		if _, ok := nextBy[id]; !ok {
			removed++
		}
	}
	added := 0
	for id := range nextBy {
		if _, ok := prevBy[id]; !ok {
			added++
		}
	}
	r.res.Stats["removed"] = removed
	// 专辑规范名沿用老库键 albums；Go 早期版本写过 album_meta，这里把两张表合并，
	// 同 id 以 albums 为准，避免升级后旧表里的其余专辑元数据被忽略。
	albums := make(map[string]model.Album)
	if r.snap != nil {
		// 旧版 album_meta 与 albums 可能同时存在：先铺旧表，再用新表覆盖同 id，
		// 不能在新表非空时直接忽略旧表里的其余条目。
		for k, v := range r.snap.AlbumMeta {
			albums[k] = v
		}
		for k, v := range r.snap.Albums {
			albums[k] = v
		}
	}
	if len(r.tracks) == 0 {
		r.j.LogC("warn", "这次扫描没有发现音频文件：请确认音乐目录路径、排除规则与目录读取权限", "scan_no_audio")
	}
	r.db = &model.Library{
		Tracks:  nextBy,
		Albums:  albums,
		Stats:   r.res.Stats,
		Orphans: r.res.Orphans,
		Updated: time.Now().Unix(),
	}
	r.added = added
	r.removed = removed
}

// dropScanSnapshot 在扫描收尾阶段放掉启动快照。空扫描保护、保留旧记录、
// 自动状态继承都依赖 prevTracks；提交写库期间锁内合并改用实时曲库，因此
// 在 execute 里用 defer 确保成功与提前返回路径都会释放这份深拷贝。
func (r *scanRun) dropScanSnapshot() {
	r.snap = nil
	r.prevTracks = nil
}

// scanCompleteForRecovery 判断一次完整扫描能否作为损坏曲库的恢复来源：
// 被中断、有坏根或存在读取失败/断链跳过路径的结果都不算完整。
func scanCompleteForRecovery(res scan.ScanResult) bool {
	return !res.Stopped && !res.Incomplete && len(res.BadRoots) == 0
}

// commitDB 提交曲库；返回 false 表示取消或写库失败。
// commitDB 供只需要一次性提交的测试/内部调用组合三步；生产 Run 会在
// precheckCommit 与 commitPrepared 之间插入 flushScanCommitCovers。
func (r *scanRun) commitDB() bool {
	mergeFiles, ok := r.precheckCommit()
	if !ok {
		return false
	}
	r.flushScanCommitCovers()
	return r.commitPrepared(mergeFiles)
}

// precheckCommit 是写库前的纯预检：路径变化歌词的磁盘存在性预查（在写锁外）
// 与取消/租约复核。必须在封面落盘与写库事务之前完成，任何失败都不产生写盘副作用。
func (r *scanRun) precheckCommit() (map[string]bool, bool) {
	// 先把路径发生变化的歌词在写锁外查完，再进写锁；合并回调里不再做 NAS stat。
	mergeFiles, prefetched := lrcPathExistsFromPaths(r.j.tracks().CurrentLrcPaths(r.db), r.db, r.j.stopRequested)
	if !prefetched {
		r.j.LogC("warn", "扫描已取消或扫描槽位租约已失效，曲库未改动", "scan_cancelled")
		r.j.SetStatus("cancelled")
		return nil, false
	}
	// 预查可能耗时；在提交写库前再检查一次取消/lease，避免用户刚点取消或槽位
	// 已被回收时曲库仍被旧 worker 替换成扫描结果。
	if r.j.stopRequested() {
		r.j.LogC("warn", "扫描已取消或扫描槽位租约已失效，曲库未改动", "scan_cancelled")
		r.j.SetStatus("cancelled")
		return nil, false
	}
	return mergeFiles, true
}

// flushScanCommitCovers 在通过保护与取消预检后、写库锁外落盘封面，并同步
// 清理规划阶段复制出的各份曲目切片与曲库 map。封面写入目录是缓存目录：
// 写库事务内最终 scanCommitGuard 即使拦下提交，孤儿封面也会被 GC 回收，
// 影响远小于音乐目录写盘；这个极小竞态窗口可以接受。
func (r *scanRun) flushScanCommitCovers() {
	r.failedCovers = flushScanCovers(&r.res)
	if len(r.failedCovers) == 0 {
		return
	}
	dropFailedScanCovers(r.failedCovers, r.prepared, r.tracks, r.scanned)
	dropFailedCoversFromLibrary(r.db, r.failedCovers)
}

// commitPrepared 在写库锁内合并并提交已经过预检与封面清理的扫描结果。
func (r *scanRun) commitPrepared(mergeFiles map[string]bool) bool {
	// 封面已在 flushScanCommitCovers 落盘并清理各份切片；这里保留 map 兜底，
	// 不再产生写盘副作用。
	dropFailedCoversFromLibrary(r.db, r.failedCovers)
	// 合并必须在写锁内面对实时曲库：r.prevTracks 是扫描启动时的旧快照，
	// 扫描期间通过接口写入的人工标记、核对结论或改名记录只存在于当前库。
	// 此前在锁外拿 r.prevTracks 合并（再叠加收尾提前清空快照）会把并发修改丢掉。
	scanTracks := r.tracks
	mergeTracks := func(cur, _ *model.Library) ([]model.Track, error) {
		// 写锁内最后复核：预查/检查之后用户取消或租约被回收时必须放弃提交。
		if err := r.j.scanCommitGuard(); err != nil {
			return nil, err
		}
		return mergeScanWithCurrentFiles(cur.TrackList(), scanTracks, r.started, mergeFiles, r.res.ChangedIDs), nil
	}
	mergeMeta := func(cur, next *model.Library, ch *store.Change) error {
		if err := r.j.scanCommitGuard(); err != nil {
			return err
		}
		changeScanAlbums(cur, next, ch)
		changeScanMeta(cur, next, ch)
		return r.j.scanCommitGuard()
	}
	var saveErr error
	if r.full {
		// 只有用户显式点击完整扫描、且本次没有任何坏根/读取失败/被中断时，
		// 才允许解除损坏保护并整库恢复；残缺扫描即使扫到了曲目也必须拒绝覆盖，
		// 除非用户看过坏路径清单并二次确认强制恢复（forceRecovery）。
		complete := scanCompleteForRecovery(r.res)
		saveErr = store.ReplaceDBWithTrackModelsMergingForFullScan(complete, r.db, scanTracks, r.res.ChangedIDs, mergeTracks, mergeMeta, r.forceRecovery)
	} else {
		saveErr = store.ReplaceDBWithTrackModelsMerging(r.db, scanTracks, r.res.ChangedIDs, mergeTracks, mergeMeta)
	}
	if saveErr != nil {
		if errors.Is(saveErr, errScanCommitAborted) {
			r.j.LogC("warn", "扫描已取消或扫描槽位租约已失效，曲库未改动", "scan_cancelled")
			r.j.SetStatus("cancelled")
			return false
		}
		if errors.Is(saveErr, store.ErrCorruptRecoveryIncomplete) {
			r.reportRecoveryBlocked(saveErr)
			return false
		}
		r.reportSaveError(saveErr)
		return false
	}
	// 封面缓存不在这里整表清空：Discover 开始时已清过旧条目，walker 扫描期间
	// 已用目录枚举预热了当前封面路径与 mtime，首屏视图可立即复用。
	if r.j.stopRequested() {
		// 取消请求/lease 失效落在“最后一次检查”之后、写库完成之前：曲库实际上
		// 已经更新，不能让收尾状态伪装成“扫描未改动”。summary/日志明确记 committed_after_cancel。
		r.committedAfterCancel = true
		r.j.LogC("warn", "扫描已写入曲库，但取消请求在提交期间到达；曲库已更新", "scan_committed_after_cancel")
	}
	if err := store.ClearScanCheckpoint(); err != nil {
		r.j.LogC("warn", "曲库已更新，但扫描断点清理失败："+err.Error(), "scan_checkpoint_clear_failed")
	}
	return true
}

// reportSaveError 是普通写库失败的任务收尾：写日志、事件并置 error。
func (r *scanRun) reportSaveError(saveErr error) {
	r.j.LogP("error", "写入曲库失败："+saveErr.Error(),
		"scan_save_failed", model.NoteParams{"detail": saveErr.Error()})
	r.j.EmitEvent(EventStage, "scan_save_failed", "曲库写入失败："+saveErr.Error(), core.DetailParams(saveErr))
	r.j.SetStatus("error")
}

// finishJob 写完成结论、诊断清单，并把封面 GC 丢到后台。
func (r *scanRun) finishJob(releaseSlot func()) {
	// 进度条的 Total 来自本次扫描文件数；跳过目录/空根保留的旧记录只在
	// 最终曲库总数里出现，不能拿来更新 Progress，否则会出现 2/1。
	scannedCount := len(r.res.Tracks)
	trackCount := len(r.tracks)
	r.j.Tick(scannedCount, "完成")
	scanCode := "scan_done"
	if r.full {
		scanCode = "scan_done_full"
	}
	r.j.SetStageC("完成", fmt.Sprintf("曲目 %d / 缺歌词 %d / 严重 %d / 警告 %d（重检 %d · 复用 %d%s）",
		trackCount, core.CfgInt(r.res.Stats, "missing"), core.CfgInt(r.res.Stats, "bad"), core.CfgInt(r.res.Stats, "warn"),
		core.CfgInt(r.res.Stats, "checked"), core.CfgInt(r.res.Stats, "reused"), map[bool]string{true: " · 全量", false: ""}[r.full]), scanCode,
		model.NoteParams{"tracks": trackCount, "missing": core.CfgInt(r.res.Stats, "missing"), "bad": core.CfgInt(r.res.Stats, "bad"), "warn": core.CfgInt(r.res.Stats, "warn"), "checked": core.CfgInt(r.res.Stats, "checked"), "reused": core.CfgInt(r.res.Stats, "reused")})
	// 前端任务条按 summary.reused / checked / full 展示，必须平铺返回，
	// 只塞在 stats 里页面读不到（之前完成时看起来“什么都没做”就是这里）。
	r.j.SetSummary(model.NoteParams{
		"tracks": trackCount, "scanned": len(r.res.Tracks), "stats": r.res.Stats, "orphans": len(r.res.Orphans),
		"reused": core.CfgInt(r.res.Stats, "reused"), "checked": core.CfgInt(r.res.Stats, "checked"),
		"added": r.added, "removed": r.removed, "instrumental": core.CfgInt(r.res.Stats, "instrumental"),
		"full": r.full, "dry_run": false,
		"cover_failed":  core.CfgInt(r.res.Stats, "cover_failed"),
		"skipped_count": r.skippedCount, "skipped_dirs": capSkippedDirs(r.res.SkippedDirs),
		"skipped_dirs_total": len(r.res.SkippedDirs), "empty_roots": r.emptyRoots,
		"committed_after_cancel": r.committedAfterCancel,
	})
	// summary 只带前 200 条跳过目录，完整清单留给 /api/scan/skipped 下载。
	SaveScanDiag(r.j.ID, r.j.Title, r.res.SkippedDirs, r.emptyRoots, r.res.BadRoots)
	// 扫描没有「逐曲目结果」，用一条阶段事件承载整体结论，客户端不必从
	// summary/日志两条路径各解析一遍。
	r.j.EmitEvent(EventStage, scanCode, fmt.Sprintf("扫描完成：曲目 %d 首", trackCount),
		model.NoteParams{"tracks": trackCount, "added": r.added, "removed": r.removed,
			"skipped": r.skippedCount, "full": r.full})
	// 任务状态置 done 时自动刮削会立刻接着启动全自动；先释放扫描槽位，
	// 避免它看到 done 后抢不到槽位而白跳过一轮。releaseSlot 幂等，
	// defer 不会把之后新任务抢到的槽位清掉。
	releaseSlot()
	r.j.SetStatus("done")
	// 扫描结束后把闲置堆立刻还给系统：Go 默认只按 GOGC 收缩堆，RSS 会长时间
	// 停在峰值附近（大库能差出上百 MB），NAS 上看着就是「扫完内存一直很高」。
	// 放在 SetStatus 之后，任务条先变「完成」，不让这次回收拖慢前端反馈。
	// 闲置堆延后 5 秒再还给系统：FreeOSMemory 会强制一次 GC 并把页归还内核，
	// 实测是扫描结束后最尖的一下。挪到任务标完成之后，前端先看到「完成」，
	// 采样曲线上也不再把这一下算进扫描峰值；期间新扫描已启动就跳过，不跟它抢。
	time.AfterFunc(5*time.Second, func() {
		if ScanSlotHeld() {
			return
		}
		debug.FreeOSMemory()
	})
	// 封面缓存 GC 放后台：MaybeCoverStoreGC 内部有 10 分钟节流和 in-flight
	// 互斥，并发调用安全；不阻塞任务条显示“完成”。下一次扫描启动后立刻
	// 中止本轮 GC，避免它拿着旧库引用快照删除新扫描正在复用的封面。
	go func() {
		defer store.RecoverLog("封面缓存回收", nil)
		coverlib.MaybeCoverStoreGC(func() bool { return ScanSlotHeld() })
	}()
}

// capSkippedDirs 限制任务 summary 里的读取失败目录条数：大库几千个目录会
// 把任务 JSON 和前端详情文本撑大。总数由调用方用 len 单独给出。
func capSkippedDirs(dirs []string) []string {
	const maxSkippedDirs = 200
	if len(dirs) > maxSkippedDirs {
		return dirs[:maxSkippedDirs]
	}
	return dirs
}
