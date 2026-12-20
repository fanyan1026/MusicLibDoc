package scan

// 扫描主循环：遍历目录、并发解析、增量对比与结果组装。
import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// scanDiscovery 是「把根目录走成文件清单」这一步的全部产出。
type scanDiscovery struct {
	roots    []string
	audio    []string
	lrc      []string
	skipped  []skippedDir
	badRoots []string
	stopped  bool
}

// rootWalk 是单个音乐根的遍历结果。
type rootWalk struct {
	audio   []string
	lrc     []string
	skipped []skippedDir
	// bad 表示这个根这次走不通（不存在、软链解析失败或遍历报错），
	// 调用方必须把它记进 BadRoots，不能让结果被当成整库替换的依据。
	bad     bool
	stopped bool
}

func scanLibraryIn(cfg Obj, prev Obj, full bool, roots []string, progress ProgressFunc, shouldStop func() bool, deferCoverFlush bool, withCheckpoint bool) ScanResult {
	// 先把根统一到配置里的规范主根，并去掉嵌套/别名重复：
	// 全库扫描和 watch 增量都经过这里，TrackID 不能因调用方传的目录顺序而漂移。
	dis := discoverScanFiles(cfg, roots, shouldStop)
	total := len(dis.audio)
	if progress != nil {
		progress(0, total, Progress{
			Text:   fmt.Sprintf("已发现 %d 个音频 / %d 个歌词", total, len(dis.lrc)),
			Code:   "scan_discovered",
			Params: Obj{"n": total, "lrc": len(dis.lrc)},
		})
	}
	prevTracks := store.DbTracks(prev)
	ctx := &scanCtx{
		cfg:    cfg,
		full:   full,
		prev:   prevTracks,
		legacy: legacyAliasTracks(cfg, dis.roots, prevTracks),
		covers: newEmbeddedCoverSession(),
		budget: newMemBudget(scanMemoryBudgetBytes),
	}
	ctx.pair, ctx.usedLrc = pairLrcFiles(dis.audio, dis.lrc)
	if withCheckpoint {
		ctx.setupCheckpoint(cfg, full, dis.roots, dis.audio, total, progress)
	}

	// 子目录不可访问：直接跳过，逐条把路径和原因写进日志，让用户自己看到
	// 是哪几个目录需要修权限。不再因为个别目录读不了就拦住整个曲库更新。
	if len(dis.skipped) > 0 {
		Logf("WARN", fmt.Sprintf("Scan skipped %d inaccessible subdirectories/files: ", len(dis.skipped)))
		for _, sk := range dis.skipped {
			Logf("WARN", "  inaccessible; skipped: "+sk.path+"："+sk.err)
		}
	}

	tracks, aliasCarried, stopped := ctx.runPool(dis.audio, total, progress, shouldStop)
	if ctx.cp != nil {
		ctx.cp.flushNow()
	}
	if stopped {
		dis.stopped = true
	}
	changedIDs := finalizeScanTracks(tracks, ctx.assignDirty)
	if shouldStop != nil && shouldStop() {
		dis.stopped = true
	}
	orphans := unpairedLrcs(dis.lrc, ctx.usedLrc)
	res := ScanResult{
		Tracks:       tracks,
		ChangedIDs:   changedIDs,
		Orphans:      orphans,
		BadRoots:     dis.badRoots,
		Stopped:      dis.stopped,
		SkippedDirs:  skippedPaths(dis.skipped),
		AliasCarried: aliasCarried,
		Stats:        scanStats(tracks, dis, orphans, full),
		coverSession: ctx.covers,
	}
	return finishScanResult(res, dis.badRoots, deferCoverFlush)
}

// discoverScanFiles 把配置里的音乐根逐个走成音频/歌词清单。
func discoverScanFiles(cfg Obj, roots []string, shouldStop func() bool) scanDiscovery {
	roots = CanonicalRoots(cfg, roots)
	skipHidden, _ := cfg["skip_hidden"].(bool)
	excludes := store.ExcludeDirs(cfg)
	d := scanDiscovery{roots: roots}
	seenRealRoots := map[string]bool{}
	for _, root := range roots {
		if shouldStop != nil && shouldStop() {
			d.stopped = true
			break
		}
		w := collectOneRoot(root, skipHidden, excludes, seenRealRoots, shouldStop)
		d.audio = append(d.audio, w.audio...)
		d.lrc = append(d.lrc, w.lrc...)
		d.skipped = append(d.skipped, w.skipped...)
		if w.bad {
			d.badRoots = append(d.badRoots, root)
		}
		if w.stopped {
			d.stopped = true
			break
		}
	}
	return d
}

// collectOneRoot 走单个音乐根，把音频与歌词按扩展名分流。
func collectOneRoot(root string, skipHidden bool, excludes map[string]bool, seenRealRoots map[string]bool, shouldStop func() bool) rootWalk {
	var w rootWalk
	logicalRoot := filepath.Clean(root)
	if st, err := os.Stat(logicalRoot); err != nil || !st.IsDir() {
		Logf("WARN", "Directory does not exist; skipped: "+logicalRoot)
		w.bad = true
		return w
	}
	// 音乐根自己或它的父目录可能是软链（比如 /vol2/link/music，link 指向
	// 存储池里的真实目录）。os.Stat 会跟随软链所以预检通过，但 filepath.Walk
	// 用 Lstat，看到的是软链本身，整棵树都扫不到、旧记录反被当成已删除。
	// 遍历真实目录，再把路径前缀映射回规范逻辑根，保证 TrackID 与配置一致。
	walkRoot, err := store.ResolveWalkRoot(logicalRoot)
	if err != nil || walkRoot == "" {
		detail := "解析结果为空"
		if err != nil {
			detail = err.Error()
		}
		Logf("WARN", "Music root symlink cannot be resolved; skipping this result: "+logicalRoot+"："+detail)
		w.bad = true
		return w
	}
	canonicalRoot := filepath.Clean(walkRoot)
	if seenRealRoots[canonicalRoot] {
		// 同一真实目录经直接路径和软链别名配置两次时，不能按两个逻辑根
		// 分别生成记录：TrackID 按逻辑路径算，会变成两条不同 ID 的重复曲目。
		Logf("WARN", "Duplicate music root (same real directory); skipped: "+logicalRoot)
		return w
	}
	seenRealRoots[canonicalRoot] = true
	files, skipped, err := iterFiles(walkRoot, skipHidden, excludes, shouldStop)
	if walkRoot != logicalRoot {
		files = remapPaths(files, walkRoot, logicalRoot)
		skipped = remapSkipped(skipped, walkRoot, logicalRoot)
	}
	w.skipped = skipped
	if err != nil {
		Logf("WARN", "Directory walk failed; skipping this result: "+root+"："+err.Error())
		w.bad = true
		return w
	}
	for _, p := range files {
		ext := fileExt(p)
		if store.IsAudioExt(ext) {
			w.audio = append(w.audio, p)
		} else if ext == ".lrc" {
			w.lrc = append(w.lrc, p)
		}
	}
	if shouldStop != nil && shouldStop() {
		w.stopped = true
	}
	return w
}

// pairLrcFiles 把目录里的 .lrc 配给音频，返回「音频→歌词」与已占用的歌词集合。
func pairLrcFiles(audio, lrcs []string) (map[string]string, map[string]bool) {
	perDirLrc, dirLrcKeys := lrcIndexByDir(lrcs)
	audioByDir := map[string][]string{}
	for _, a := range audio {
		d := filepath.Dir(a)
		audioByDir[d] = append(audioByDir[d], a)
	}
	pair := map[string]string{}
	usedLrc := map[string]bool{}
	for _, a := range audio {
		pairOneLrc(a, perDirLrc, dirLrcKeys, pair, usedLrc)
	}
	// 兜底：目录里只有一首歌、只剩一份没人认领的 lrc
	for _, a := range audio {
		pairSingleAudioDirLrc(a, audioByDir, perDirLrc, dirLrcKeys, pair, usedLrc)
	}
	return pair, usedLrc
}

// lrcIndexByDir 按目录索引歌词，同时把每个目录的 key 排好序。
func lrcIndexByDir(lrcs []string) (map[string]map[string]string, map[string][]string) {
	perDirLrc := map[string]map[string]string{}
	for _, p := range lrcs {
		d := filepath.Dir(p)
		if perDirLrc[d] == nil {
			perDirLrc[d] = map[string]string{}
		}
		perDirLrc[d][strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))] = p
	}
	// 目录内 lrc 按键排序后再匹配：同一目录有多份同 key 的 .lrc 时，
	// 遍历 map 的随机顺序会让两次扫描选中不同的文件，lrc_path 抖动还会
	// 触发重新检测。
	dirLrcKeys := map[string][]string{}
	for d, lm := range perDirLrc {
		keys := make([]string, 0, len(lm))
		for k := range lm {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		dirLrcKeys[d] = keys
	}
	return perDirLrc, dirLrcKeys
}

// pairOneLrc 给单首音频找歌词：同名 → 去序号同名 → 去版本名同名。
func pairOneLrc(a string, perDirLrc map[string]map[string]string, dirLrcKeys map[string][]string, pair map[string]string, usedLrc map[string]bool) {
	d := filepath.Dir(a)
	stem := strings.TrimSuffix(filepath.Base(a), filepath.Ext(a))
	lm := perDirLrc[d]
	if cand, ok := lm[stem]; ok && !usedLrc[cand] {
		pair[a] = cand
		usedLrc[cand] = true
		return
	}
	clean := core.StripTrackPrefix(stem)
	for _, s := range dirLrcKeys[d] {
		p := lm[s]
		if usedLrc[p] {
			continue
		}
		if core.NormKey(s) == core.NormKey(stem) || (clean != "" && core.NormKey(s) == core.NormKey(clean)) {
			pair[a] = p
			usedLrc[p] = true
			return
		}
	}
	base := core.NormKey(stripVersionSuffix(core.OrDefault(clean, stem)))
	for _, s := range dirLrcKeys[d] {
		p := lm[s]
		if usedLrc[p] {
			continue
		}
		if base != "" && base == core.NormKey(stripVersionSuffix(s)) {
			pair[a] = p
			usedLrc[p] = true
			return
		}
	}
}

// pairSingleAudioDirLrc 是兜底规则：目录里只有一首歌、只剩一份没人认领的 lrc。
func pairSingleAudioDirLrc(a string, audioByDir map[string][]string, perDirLrc map[string]map[string]string, dirLrcKeys map[string][]string, pair map[string]string, usedLrc map[string]bool) {
	if _, ok := pair[a]; ok {
		return
	}
	d := filepath.Dir(a)
	if len(audioByDir[d]) != 1 {
		return
	}
	var left []string
	for _, s := range dirLrcKeys[d] {
		if p := perDirLrc[d][s]; !usedLrc[p] {
			left = append(left, p)
		}
	}
	if len(left) == 1 {
		pair[a] = left[0]
		usedLrc[left[0]] = true
	}
}

// scanJob 是一首曲目在并发池里的输入与产出。
type scanJob struct {
	idx       int
	path      string
	rec       Obj
	aliasFrom string
}

// scanCtx 是并发解析阶段共享的只读上下文。
type scanCtx struct {
	cfg     Obj
	full    bool
	prev    map[string]interface{}
	legacy  map[string]legacyTrack
	pair    map[string]string
	usedLrc map[string]bool
	covers  *embeddedCoverSession
	budget  *memBudget
	resume  map[string]resumedScanTrack
	cp      *scanCheckpoint
	// assignDirty 记录「专辑归组字段被重新推断过」的曲目。复用曲目（签名未变）
	// 也会因为别名表、地区规则或同专辑新增曲目而改变 artist_id / album_id /
	// album_artist，这些变化不在 status/issues 里，必须单独标脏才会落盘。
	assignDirty map[string]bool
	// poolPanics 统计扫描池里 worker / 喂料 goroutine 的 panic 次数。
	// 大于 0 表示本次结果缺曲目，只能按「未完成」返回，不能拿去覆盖整库。
	poolPanics int32
}

// markAssignDirty 由 assignAlbumArtists 回调，登记归组字段发生变化的曲目。
// 专辑归组字段的重算不在收尾判定里，复用曲目换了 album_artist / album_id
// 也必须单独标脏，否则扫描结果对了但库不更新。
func (c *scanCtx) markAssignDirty(id string) {
	if id == "" {
		return
	}
	if c.assignDirty == nil {
		c.assignDirty = map[string]bool{}
	}
	c.assignDirty[id] = true
}

// runPool 起 worker 池解析全部音频，返回曲目与别名迁移表；stopped 供调用方合并。
func (c *scanCtx) runPool(audio []string, total int, progress ProgressFunc, shouldStop func() bool) ([]Obj, map[string]string, bool) {
	// 逐曲目处理期间复用 stat：一首会在内存预算、签名、mtime、歌词签名里反复
	// 查同一个文件。发现阶段在调用方，刻意不开，保证每首签名取自处理时刻。
	beginStatMemo()
	defer endStatMemo()
	tracks, pending, aliasCarried := c.initResumePool(audio, total)
	jobsCh := make(chan scanJob, 4)
	workers := scanWorkerCount(c.cfg)
	// 缓冲只为吸收 worker 抖动，不需要按曲目总数预分配：几千首的库
	// 直接开 total+1 的缓冲会白占一段常驻内存。
	results := make(chan scanJob, workers*2)
	// 节流器整次扫描共用一个：所有 worker 抢同一个令牌桶，合计每秒放行的
	// 曲目数才是档位里那个值。全速档 limiter 为 nil，worker 里零开销。
	// 进程降权不在这里做：它要盖住收尾判重和写库，由任务层整体 defer。
	pace, paceCtx, stopPace := startScanPool(c.cfg, shouldStop)
	defer stopPace()
	paceStarted := time.Now()
	c.startPoolGoroutines(jobsCh, results, pending, shouldStop, workers, pace, paceCtx)
	count := len(tracks)
	for j := range results {
		if count >= total {
			// 收满后仍有结果（总数估计偏小，或断点恢复比预期多）：不再入账，
			// 但必须把通道读干，否则 worker 会卡在发送上永不返回、goroutine 泄漏。
			continue
		}
		count++
		if j.rec != nil {
			tracks = append(tracks, j.rec)
			if c.cp != nil {
				c.cp.record(j.path, j.rec, j.aliasFrom)
			}
			if j.aliasFrom != "" {
				aliasCarried[core.Str(j.rec["id"])] = j.aliasFrom
			}
		}
		if progress != nil {
			progress(count, total, Progress{Text: filepath.Base(j.path)})
		}
	}
	// 只有「收结果」和「标专辑艺人」之后的状态才算数：取消标记是单调的，
	// 前面再读一次也只会拿到同一个 false。
	assignAlbumArtistsMark(tracks, c.markAssignDirty)
	stopped := shouldStop != nil && shouldStop()
	if c.poolIncomplete() {
		// 有 worker 或喂料崩过：结果缺曲目，按「未完成」返回，任务层不会提交。
		Logf("ERROR", "扫描池有 goroutine 异常退出，本次扫描结果不完整，放弃提交")
		stopped = true
	}
	if line := pace.summary(len(tracks), time.Since(paceStarted)); line != "" {
		Logf("INFO", line)
	}
	return tracks, aliasCarried, stopped
}

// initResumePool 把断点恢复的曲目先放进结果，其余文件留给 worker 池处理。
func (c *scanCtx) initResumePool(audio []string, total int) ([]Obj, []string, map[string]string) {
	tracks := make([]Obj, 0, total)
	aliasCarried := map[string]string{}
	pending := make([]string, 0, len(audio))
	for _, a := range audio {
		if rt, ok := c.resume[a]; ok && rt.rec != nil {
			tracks = append(tracks, rt.rec)
			if rt.aliasFrom != "" {
				aliasCarried[core.Str(rt.rec["id"])] = rt.aliasFrom
			}
			continue
		}
		pending = append(pending, a)
	}
	return tracks, pending, aliasCarried
}

// scanWorkerCount 决定并发数。复用本次扫描已经读进来的 cfg，别为拿 worker
// 数再整份读一次配置。
func scanWorkerCount(cfg Obj) int {
	workers := core.CfgInt(cfg, "scan_workers")
	if workers <= 0 {
		workers = 4
	}
	if workers > 8 {
		// 上限 8：机械盘阵列上再多只会增加随机寻道，不会更快。
		workers = 8
	}
	return workers
}

// feedScanJobs 按顺序投喂音频路径；取消时先关预算再关队列。
// workersGone 在 worker 全部退出后关闭：发送是阻塞的，worker 崩光之后必须能被
// 它打断，否则喂料 goroutine 会永久堵在 jobsCh 上、连带整个 audio 切片泄漏。
func feedScanJobs(jobsCh chan<- scanJob, audio []string, workersGone <-chan struct{}, shouldStop func() bool, budget *memBudget) {
	stopped := false
	for i, a := range audio {
		if shouldStop != nil && shouldStop() {
			stopped = true
			break
		}
		select {
		case jobsCh <- scanJob{idx: i, path: a}:
		case <-workersGone:
			// 已经没有 worker 会取任务了：guardWorker 已记过 poolPanics，
			// runPool 会把本次扫描判成残缺、任务层放弃提交。
			Logf("ERROR", "扫描 worker 全部退出，停止喂料")
			budget.Close()
			close(jobsCh)
			return
		}
	}
	if stopped {
		// 取消后先关预算再关队列：正在等内存的 worker 会立刻返回 0 退出，
		// 否则它们要等手上那个几百 MB 的文件读完才能让出（进程看起来像没停）。
		budget.Close()
	}
	close(jobsCh)
}

// process 解析单首曲目。一个曲目坏掉不能带走整个扫描进程：InspectTrack 之后的
// applyManual / 旧记录合并同样可能 panic，必须整段兜住。
func (c *scanCtx) process(j scanJob) (rec Obj, aliasFrom string) {
	id := TrackID(j.path)
	old, aliasFrom := c.lookupOld(id)
	defer func() {
		if r := recover(); r != nil {
			Logf("ERROR", fmt.Sprintf("Check failed %s: %v", j.path, r))
			if old != nil {
				// 解析器 panic 不等于文件已删除：保留旧记录，只更新路径，
				// 避免全库扫描把一首畸形文件从曲库里静默抹掉。
				rec = core.CloneObj(old)
				rec["path"] = j.path
				if aliasFrom != "" {
					rec["id"] = id
				}
				dropInvalidCoverRef(rec)
				return
			}
			rec = nil
		}
	}()
	return c.buildTrack(j, id, old, aliasFrom)
}

// lookupOld 找这首歌的旧记录。旧库可能把同一个文件记在软链别名路径下，
// 扫描统一到主路径后 ID 变了，必须把别名旧记录当作这首歌的旧记录，否则
// 人工标记、核对结论会随别名记录一起被删掉。复用判定要求路径相同，
// 所以这里不会被误复用。
func (c *scanCtx) lookupOld(id string) (Obj, string) {
	old, _ := c.prev[id].(Obj)
	if old != nil {
		return old, ""
	}
	if lg, ok := c.legacy[id]; ok {
		return lg.rec, lg.id
	}
	return nil, ""
}

// transHintOf 把旧记录上的「官方译文」来源标记转成 inspect 提示。
// 扫描只重算文件状态，不重新判定歌词来源，所以这个标记必须沿旧记录带进来；
// 丢掉它会让「平台明确没有译文」的弱提示在每次全库扫描后变回强提示。
//
// 但这个标记描述的是「磁盘上这份正文」，不是曲目本身。用户手动编辑 .lrc、
// 或第三方工具/同步盘覆盖歌词之后，旧标记就与正文脱钩了，继续沿用会把原词
// 当译文处理（双语整理会直接改坏原词）。所以只有歌词签名与旧记录一致时才
// 沿用，否则丢弃，让内容判定重新跑一遍。
func transHintOf(old Obj, lrcSig []interface{}) Obj {
	if old == nil {
		return nil
	}
	v, ok := old["lrc_trans"].(bool)
	if !ok {
		return nil
	}
	// 旧记录缺歌词签名（早期库）时无法判断正文有没有变，保守沿用原标记。
	if sig, ok := old["sig"].([]interface{}); ok && len(sig) >= 2 {
		if prev, ok := sig[1].([]interface{}); ok {
			// 只比正文 md5：touch 或只改 mtime 不算换了歌词，重扫得到的是同样的
			// 结论，没必要把平台给出的证据丢掉。
			if oldSum, newSum := lrcContentSum(prev), lrcContentSum(lrcSig); oldSum != "" && oldSum != newSum {
				return nil
			}
		}
	}
	return Obj{"lrc_trans": v}
}

// lrcContentSum 取歌词签名里的正文 md5；签名不可用时返回空串。
func lrcContentSum(sig []interface{}) string {
	if len(sig) < 3 {
		return ""
	}
	return core.Str(sig[2])
}

// buildTrack 解析并合并旧记录状态，产出本次扫描的曲目记录。
func (c *scanCtx) buildTrack(j scanJob, id string, old Obj, aliasFrom string) (Obj, string) {
	lp := c.pair[j.path]
	var lrcSig []interface{}
	if c.full {
		lrcSig = LrcSigArr(lp)
	} else {
		lrcSig = LrcSigArrCached(lp, old)
	}
	sig := TrackSig(j.path, lrcSig, c.cfg)
	if !c.full && old != nil && core.Str(old["path"]) == j.path && core.Str(old["rules"]) == RulesVer {
		if oldSig, ok := old["sig"]; ok && SameSig(oldSig, sig) {
			rec := core.CloneObj(old)
			rec["reused"] = true
			return rec, aliasFrom
		}
	}
	// 按文件大小申请全局内存预算：M4A / WAV / APE 仍可能整文件读入，
	// 仅靠 4 个 worker 挡不住大文件并发峰值。
	weight := c.budget.acquire(estimatedReadBytes(j.path))
	if weight == 0 {
		// 预算已关闭：扫描被取消了，排在后面的曲目不再读盘。
		return nil, ""
	}
	defer c.budget.release(weight)
	rec := inspectTrackWithCovers(j.path, lp, c.cfg, c.covers, transHintOf(old, lrcSig))
	if rec == nil {
		return nil, ""
	}
	if AudioReadFailed(rec) && old != nil {
		// 全库扫描遇到暂时读不了的文件时，inspect 只能给出文件名/目录名兜底值。
		// 有旧记录就沿用它，避免把有效标题/歌手/专辑/标签/时长/封面覆盖成假值；
		// 路径和签名仍用本次扫描结果，下一次能读时再正常更新。
		oldMtime := rec["mtime"]
		rec = core.CloneObj(old)
		rec["path"] = j.path
		if oldMtime != nil {
			rec["mtime"] = oldMtime
		}
		// 旧封面必须仍在磁盘上且是非空普通文件；否则清掉引用，
		// 让前端回退到重新探测/内嵌封面，而不是指向一个 404 路径。
		dropInvalidCoverRef(rec)
	}
	// 读音频失败标记只服务于本次扫描判断，不进扫描结果/曲库。
	ClearAudioReadError(rec)
	rec["sig"] = sig
	rec["rules"] = RulesVer
	rec["reused"] = false
	if old != nil {
		inheritOldTrackState(rec, old)
	}
	ApplyManual(rec, ManualOf(old), ManualOf(rec))
	if aliasFrom != "" {
		// 记录必须改用主路径的 ID，否则写库时仍落在旧别名 ID 上，下次扫描
		// 找不到对应记录，人工字段还是会丢。上面按旧记录合并只覆盖了
		// 核对结论和 manual，其余随曲目保存的状态在这里补齐。
		rec["id"] = id
		inheritAliasState(rec, old)
	}
	return rec, aliasFrom
}

// inheritOldTrackState 搬运旧记录里与解析结果无关的人工/核对状态。
func inheritOldTrackState(rec, old Obj) {
	if ov, ok := old["verify"]; ok {
		rec["verify"] = ov
		ApplyVerdict(rec, RulesVer)
	}
	if oc, ok := old["compare"]; ok {
		rec["compare"] = oc
		ApplyCompare(rec, RulesVer)
	}
	if _, ok := old["edited_at"]; ok {
		rec["edited_at"] = old["edited_at"]
	}
	if ov, ok := old["lyric_review"]; ok {
		rec["lyric_review"] = ov
	}
}
