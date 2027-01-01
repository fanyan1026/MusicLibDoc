package jobs

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 增量扫描必须与手动/自动扫描共用 扫描槽位：整库扫描结束时会用「扫描
// 开始时」的快照做 ReplaceDBWithMerge，若增量写库与它并发，扫描期间新增的
// 曲目不在其 next 里，会被整库替换直接抹掉。所以这里不再单开槽位，而是和
// StartScan 一样抢 扫描槽位；抢不到就不排队，由 watch.go 的防抖重试。

// watchRun 是一次增量扫描的执行状态：变化根、扫描结果、需删除的曲目与保护目录。
type watchRun struct {
	j          *Job
	dirs       []string
	cfg        scan.Config
	cfgSnap    *store.Config
	snap       *model.Library
	prevTracks []model.Track
	roots      []string

	res scan.ScanResult

	// covered 是本次被完整覆盖的顶层音乐根，只有它们参与空根保护。
	covered      []string
	emptyRoots   []string
	removalRoots []string
	protectDirs  []string

	tmap         []model.Track
	prepared     []model.Track
	failedCovers map[string]bool
	scanned      []model.Track
	removeIDs    []string
	orphans      []string
	warning      string
}

// startWatchScan 把一个（或一批）变化目录纳入增量扫描。dirs 为空表示全库
// （inotify 溢出兜底）。任务复用 Default 队列，并占用重任务槽位。
func (m *Manager) startWatchScan(dirs []string) *Job {
	scanLease, scanMeta, ok := reserveScanJobSlot()
	if !ok {
		// 手动扫描/全自动正在占用槽位：不排队，由 watch.go 防抖重试。
		return nil
	}
	title := "实时监控 · 增量扫描"
	j := m.newJobEx(title, "watchscan", true, func(j *Job) {
		attachScanLease(j, scanLease, scanMeta)
	})
	r := &watchRun{j: j, dirs: dirs}
	return m.SubmitTask(j, r)
}

// Run 实现 jobruntime.Task：幂等释放槽位，写库完成后先放开槽位让 StartAuto 抢到。
func (r *watchRun) Run(j *Job) {
	var slotReleased atomic.Bool
	releaseSlot := func() {
		if slotReleased.CompareAndSwap(false, true) {
			j.ReleaseQueuedSlots()
		}
	}
	defer releaseSlot()
	r.execute(releaseSlot)
}

// execute 取配置 → 归一化变化目录 → 扫描 → 三道保护 → 写库 → 收尾。
func (r *watchRun) execute(releaseSlot func()) {
	cfgSnap := store.LoadConfigSnapshot()
	r.cfgSnap = cfgSnap
	r.cfg = scan.ConfigFromSnapshot(cfgSnap)
	// 和手动扫描用同一档降权：增量扫描是后台触发的，更该把 CPU 让给下载与
	// 转码。降权要盖住收尾判重与写库，所以整段 defer。
	restorePrio := scan.StartScanPriority(r.cfg)
	defer restorePrio()
	if !r.prepare() {
		return
	}
	r.scan()
	defer r.res.ReleaseEmbeddedCovers()
	if !r.guardResult() {
		return
	}
	// 纯规划阶段只复制扫描结果，不落盘；封面在 commitDB 通过取消检查后、
	// 进入写库事务前才 flush 并同步清理已构建的切片。
	r.prepared = copyScanTracks(&r.res)
	r.plan()
	if !r.commitDB() {
		return
	}
	r.finish(releaseSlot)
}

// prepare 取快照并归一化变化目录；过滤掉已排除/不在配置内的目录，并去掉
// 父子重复（父目录已覆盖子目录）。
func (r *watchRun) prepare() bool {
	r.snap = dbScanSnapshot()
	r.prevTracks = r.snap.TrackList()
	r.roots = normalizeWatchRootsWithConfig(r.cfgSnap, r.dirs)
	if len(r.roots) == 0 {
		r.j.LogC("warn", "没有需要扫描的变化目录", "watch_no_changes")
		r.j.SetStatus("done")
		return false
	}
	r.j.SetStageC("检测", fmt.Sprintf("增量扫描 %d 个变化目录", len(r.roots)), "watch_scan_start", model.NoteParams{"n": len(r.roots)})
	r.j.LogP("info", "实时监控触发："+strings.Join(shortPaths(r.roots, 3), "；"), "watch_trigger", model.NoteParams{"roots": strings.Join(shortPaths(r.roots, 3), "；")})
	return true
}

func (r *watchRun) scan() {
	r.res = scan.ScanLibraryInDeferred(r.cfg, r.snap, false, r.roots, func(i, total int, p scan.Progress) {
		if total > 0 {
			r.j.SetTotal(total)
		}
		tickScanProgress(r.j, i, p)
	}, r.j.stopRequested, r.j.Logf)
}

// guardResult 只拦取消：单个目录暂时不可访问（挂载抖动）不是致命错误，
// 记录后继续，跳过该目录、不整库替换，也不删除它的曲目。
func (r *watchRun) guardResult() bool {
	if r.j.stopRequested() || r.res.Stopped {
		r.j.LogC("warn", "增量扫描已取消或扫描槽位租约已失效，曲库未改动", "watch_scan_cancelled")
		r.j.SetStatus("cancelled")
		return false
	}
	if len(r.res.BadRoots) > 0 {
		r.j.LogP("warn", "部分目录不可访问，已跳过："+strings.Join(r.res.BadRoots, "；"), "watch_bad_roots",
			model.NoteParams{"roots": strings.Join(r.res.BadRoots, "；")})
	}
	return true
}

// plan 算删除范围、保护目录、自动刮削基线与待移除的曲目。
func (r *watchRun) plan() {
	// 不可访问的目录不能参与删除判定：挂载抖动时该目录下所有曲目都会因为
	// 「本次扫描结果里不存在」而被误删。只在安全的根目录范围内删曲目。
	// 扫描本身用 CanonicalRoots 的主根；删除范围还必须包含同一真实目录的
	// 其它配置别名，否则旧库里按别名写入的记录不会随本次增量清掉。
	// scanned/tmap 是纯规划副本；真正落盘封面在 commitDB 通过取消预检之后。
	r.scanned = r.prepared
	r.removalRoots = watchRemovalRoots(scan.AliasRoots(r.cfg, r.roots), r.res.BadRoots)
	r.covered = r.coveredTopRoots()
	r.emptyRoots = suspiciousEmptyRoots(r.cfg, r.covered, r.prevTracks, r.scanned, r.res.BadRoots)
	r.protectDirs = r.protectedDirs()
	if len(r.emptyRoots) > 0 {
		r.j.LogP("warn", "以下音乐根上次有曲目、本次扫到 0 首，已保留其旧记录，防止空挂载点误删曲库："+strings.Join(r.emptyRoots, "；"),
			"watch_empty_roots", model.NoteParams{"roots": strings.Join(r.emptyRoots, "；")})
	}
	r.tmap = r.carryTracks()
	r.removeIDs = r.removalIDs()
	r.orphans = mergeWatchOrphansSkip(r.snap.Orphans, r.res.Orphans, r.removalRoots, r.protectDirs)
}

// coveredTopRoots 收集被本次变化目录完整覆盖的顶层音乐根（去重）。
// 只有完整覆盖顶层根时才做空根保护：普通子目录变空是正常的删除事件，
// 不能据此保留整个音乐根的旧记录。
func (r *watchRun) coveredTopRoots() []string {
	var out []string
	seen := map[string]bool{}
	for _, topRoot := range r.cfgSnap.MusicRoots() {
		candidate, ok := topRootCandidate(r.cfg, topRoot, r.roots)
		if !ok {
			continue
		}
		key := filepath.Clean(candidate)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, candidate)
	}
	return out
}

// topRootCandidate 判断一个顶层音乐根是否落在本次扫描范围内，返回用于空根
// 保护的候选路径。别名根的字面路径不在主根范围内，用规范主根做覆盖判断；
// 普通嵌套子根仍保留自己的路径，避免把「某个子根变空」误判成整个父根变空、
// 或反过来漏掉子根的空根保护。
func topRootCandidate(cfg scan.Config, topRoot string, roots []string) (string, bool) {
	if underSkippedPath(topRoot, roots) {
		return topRoot, true
	}
	canonical := scan.CanonicalRoots(cfg, []string{topRoot})
	if len(canonical) != 1 || !underSkippedPath(canonical[0], roots) {
		return "", false
	}
	return canonical[0], true
}

// protectedDirs 是「记录不许删」的目录并集：跳过目录、可疑空根、坏根，
// 以及它们在配置别名下的展开路径。
// 旧记录可能来自配置别名的路径。保护/删除判定都要把别名展开，
// 否则同一个坏根或空根从软链路径命中时仍可能误删。
func (r *watchRun) protectedDirs() []string {
	dirs := append(append([]string{}, r.res.SkippedDirs...), r.emptyRoots...)
	dirs = append(dirs, scan.AliasRoots(r.cfg, r.res.SkippedDirs)...)
	dirs = append(dirs, scan.AliasRoots(r.cfg, r.emptyRoots)...)
	dirs = append(dirs, scan.AliasRoots(r.cfg, r.res.BadRoots)...)
	return dirs
}

// carryTracks 生成变化记录：保留自动刮削基线、无损结论与人工字段，和完整扫描口径一致。
func (r *watchRun) carryTracks() []model.Track {
	return carryAutoStateTracks(append([]model.Track(nil), r.scanned...), r.prevTracks, r.res.AliasCarried, r.res.ChangedIDs)
}

// removalIDs 只删除「路径落在本次扫描根目录内、但扫描结果里已经不存在」的
// 曲目。绝不因为一次局部扫描就删除库外或其它目录的曲目；跳过目录和可疑
// 空根里的文件没被可靠枚举到，也不代表已经删除。
func (r *watchRun) removalIDs() []string {
	var ids []string
	nextBy := trackIndex(r.tmap)
	for _, t := range r.prevTracks {
		if _, still := nextBy[t.ID]; still {
			continue
		}
		if scan.UnderSkipped(t.Path, r.protectDirs) {
			continue
		}
		if inAnyRoot(t.Path, r.removalRoots) {
			ids = append(ids, t.ID)
		}
	}
	return ids
}

// commitDB 写库：曲目与孤立歌词必须在同一次写库中更新，否则新增/删除/配对
// LRC 后页面会长期保留上次全库扫描时的 orphan 状态。
func (r *watchRun) commitDB() bool {
	if r.j.stopRequested() {
		r.j.LogC("warn", "增量扫描已取消或扫描槽位租约已失效，曲库未改动", "watch_scan_cancelled")
		r.j.SetStatus("cancelled")
		return false
	}
	// 取消预检通过后才落盘封面（写库锁外），并同步清理规划阶段复制出的
	// scanned/prepared 与 tmap；落盘失败映射到缓存目录，事务内最终 guard
	// 若拦下提交留下的孤儿封面由 GC 回收，不影响音乐目录。
	r.failedCovers = flushScanCovers(&r.res)
	dropFailedScanCovers(r.failedCovers, r.prepared, r.scanned, r.tmap)
	if err := store.DbTracksChangeErr(func(_ *model.Library, tracks []model.Track, ch *store.Change) error {
		if err := r.j.scanCommitGuard(); err != nil {
			return err
		}
		for _, rec := range mergeWatchScanTracks(tracks, r.prevTracks, r.tmap) {
			ch.SetTrack(rec.ID, rec)
		}
		for _, id := range r.removeIDs {
			ch.DelTrack(id)
		}
		ch.SetMeta("orphans", r.orphans)
		return r.j.scanCommitGuard()
	}); err != nil {
		if errors.Is(err, errScanCommitAborted) {
			r.j.LogC("warn", "增量扫描已取消或扫描槽位租约已失效，曲库未改动", "watch_scan_cancelled")
			r.j.SetStatus("cancelled")
			return false
		}
		r.j.LogP("error", "增量扫描写入曲库失败："+err.Error(), "watch_save_failed", model.NoteParams{"detail": err.Error()})
		r.j.SetStatus("error")
		return false
	}
	// 封面缓存已在本次扫描开始时清理并由 walker 预热，不能在这里整表清掉。
	return true
}

// finish 写结论、记账、写诊断、释放槽位并触发自动刮削。
func (r *watchRun) finish(releaseSlot func()) {
	// 全根为空：本次完整覆盖的顶层音乐根都「上次有曲目、这次 0 首」，
	// 旧记录被保护住，但任务条只会显示 0 首，看起来像什么都没发生。
	// 增量扫描不做整库替换，所以这里只给明确提示，不阻止写库。
	if len(r.res.Tracks) == 0 && len(r.emptyRoots) > 0 && len(r.emptyRoots) == len(r.covered) {
		r.warning = "本次增量扫描没有发现音频文件：可疑空根下的旧记录已保留，曲库未清空"
		r.j.LogP("warn", r.warning+"。若确实已清空这些音乐根，请手动删除对应曲目。", "watch_empty_library", model.NoteParams{})
	}
	// 入库记账：扫描是「文件已经出现在库里」的唯一事实来源。
	// 这里只认「本次新增」——曲目 id 由路径生成，移动会表现为一增一删，
	// 所以新增判定足以覆盖「用户投放」和「整理落位」两种情况。
	// 已经由整理任务记过 placed 的，改成 scanned；其余记为手动投放。
	recordIntakeOnScan(r.prevTracks, r.tmap, r.res.AliasCarried, r.j.Logf)
	r.j.Tick(len(r.tmap), "完成")
	r.j.SetStageC("完成", fmt.Sprintf("更新 %d 首，移除 %d 首", len(r.tmap), len(r.removeIDs)), "watch_scan_done",
		model.NoteParams{"updated": len(r.tmap), "removed": len(r.removeIDs)})
	if len(r.res.SkippedDirs) > 0 {
		r.j.LogP("warn", fmt.Sprintf("有 %d 个目录读取失败，这些目录下的旧记录已保留；完整清单可在任务完成后下载", len(r.res.SkippedDirs)),
			"watch_skipped_dirs", model.NoteParams{"n": len(r.res.SkippedDirs)})
	}
	if len(r.res.AliasCarried) > 0 {
		r.j.LogP("info", fmt.Sprintf("有 %d 首曲目原先记录在旧别名路径下，已改为当前音乐目录的路径，人工标记与核对结果已保留", len(r.res.AliasCarried)),
			"watch_alias_carried", model.NoteParams{"n": len(r.res.AliasCarried)})
	}
	SaveScanDiag(r.j.ID, r.j.Title, r.res.SkippedDirs, r.emptyRoots, r.res.BadRoots)
	r.j.SetSummary(model.NoteParams{
		"tracks": len(r.tmap), "removed": len(r.removeIDs), "dirs": len(r.roots), "watch": true,
		"empty_roots": r.emptyRoots, "warning": r.warning,
		"skipped_count": len(r.res.SkippedDirs), "skipped_dirs": capSkippedDirs(r.res.SkippedDirs),
		"skipped_dirs_total": len(r.res.SkippedDirs),
	})
	// 必须先释放扫描槽位，否则 trigger 里的 StartAuto 抢不到同一个槽位；
	// 也要先于 SetStatus("done")，否则前端一看到 done 就点扫描会撞上 409。
	releaseSlot()
	r.j.SetStatus("done")
	// 变化曲目写库后立刻触发自动刮削（若开启）：只处理本次新增/变更且仍
	// 有问题的曲目，复用现有 StartAuto 链路，不再等人工补漏。
	m := r.j.owner
	if m == nil {
		m = Default
	}
	triggerWatchAutoScrape(m, r.tmap)
}

func intakesDonor(led *intake.Ledger, path string) bool {
	// 只判断是否已有记录；placed -> scanned 由后面的 advancePlacedIntake
	// 批量推进。原先在这里逐条 UpdateChecked，会把整份 intake.json 重写 N 遍。
	_, ok := led.FindByDst(path)
	return ok
}

// mergeWatchOrphansSkip 与 MergeWatchOrphans 相同，但额外保护本次被跳过的子目录：
// 子目录因权限/SMB 抖动被 SkipDir 时，里面的歌词文件并没有消失，旧记录不能删。
func mergeWatchOrphansSkip(current, scanned, scannedRoots, skipped []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(current)+len(scanned))
	for _, p := range current {
		if seen[p] {
			continue
		}
		// 落在扫描根内、且这次真的枚举过的子目录 → 旧的孤立记录确实失效；
		// 落在被跳过目录里的保留，等下次扫到再判断。
		if inAnyRoot(p, scannedRoots) && !scan.UnderSkipped(p, skipped) {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	for _, p := range scanned {
		if !inAnyRoot(p, scannedRoots) || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func normalizeWatchRootsWithConfig(snap *store.Config, dirs []string) []string {
	if snap == nil {
		return nil
	}
	rawCfg := scan.ConfigFromSnapshot(snap)
	configured := snap.MusicRoots()
	if len(dirs) == 0 {
		return scan.CanonicalRoots(rawCfg, configured)
	}
	policy := snap.RootPolicyForRoots(configured)
	valid := map[string]bool{}
	for _, d := range configured {
		valid[filepath.Clean(d)] = true
	}
	out := []string{}
	seen := map[string]bool{}
	for _, d := range dirs {
		d = filepath.Clean(d)
		if !valid[d] && !policy.CheckLoose(d).Allow {
			continue
		}
		// 显式配置的根自身豁免；其余路径按解析后的真实目标检查隐藏目录与
		// exclude_dirs，正常名字的软链指向排除目录时不能成为新的监听根。
		if !valid[d] && scan.PathBlockedByScanRules(rawCfg, d, policy.AllowedSymlinkRoots()) {
			continue
		}
		if seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	// 去掉被已包含目录覆盖的子目录，减少重复扫描。
	sort.Strings(out)
	var compact []string
	for _, d := range out {
		covered := false
		for _, p := range compact {
			if d == p || strings.HasPrefix(d, p+string(filepath.Separator)) {
				covered = true
				break
			}
		}
		if !covered {
			compact = append(compact, d)
		}
	}
	// 同一真实目录的多个逻辑别名、以及父目录软链下的子根，必须映射回
	// 配置里的主逻辑根；否则 watch 增量和全库扫描会各选一个别名生成 TrackID。
	return scan.CanonicalRoots(rawCfg, compact)
}

func inAnyRoot(path string, roots []string) bool {
	if path == "" {
		return false
	}
	for _, r := range roots {
		if path == r || strings.HasPrefix(path, r+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// watchRemovalRoots 从删除判定范围里剔除本次不可访问的目录。
// 只传路径完全相等的项：BadRoots 来自 roots 本身，不是任意子串。
func watchRemovalRoots(roots, badRoots []string) []string {
	if len(badRoots) == 0 {
		return roots
	}
	bad := make(map[string]bool, len(badRoots))
	for _, b := range badRoots {
		bad[filepath.Clean(b)] = true
	}
	out := make([]string, 0, len(roots))
	for _, r := range roots {
		if !bad[filepath.Clean(r)] {
			out = append(out, r)
		}
	}
	return out
}

func shortPaths(paths []string, n int) []string {
	out := []string{}
	for i, p := range paths {
		if i >= n {
			break
		}
		out = append(out, filepath.Base(p))
	}
	if len(paths) > n {
		out = append(out, fmt.Sprintf("等 %d 个", len(paths)))
	}
	return out
}

func watchDebounceOf(w map[string]any) time.Duration {
	now := watchDebounceDefault
	if w != nil {
		now = time.Duration(int(core.NumOr(w["debounce_seconds"], float64(watchDebounceDefault/time.Second)))) * time.Second
	}
	return clampWatchDebounce(now)
}

func watchDebounceFromSnapshot(cfg *store.Config) time.Duration {
	if cfg == nil {
		return time.Duration(store.DefaultWatchDebounceSeconds) * time.Second
	}
	sec := cfg.Watch.DebounceSeconds
	if sec <= 0 {
		sec = store.DefaultWatchDebounceSeconds
	}
	return time.Duration(sec) * time.Second
}

func clampWatchDebounce(now time.Duration) time.Duration {
	if now < watchDebounceMin {
		now = watchDebounceMin
	}
	if now > watchDebounceMax {
		now = watchDebounceMax
	}
	return now
}
