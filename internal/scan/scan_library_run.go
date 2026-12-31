package scan

// 扫描主循环：串起 walker → pairer → Analyzer → Pool → Writer，只保留编排。
import (
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func prevTrackIndex(prev *model.Library) map[string]model.Track {
	if prev == nil {
		return nil
	}
	return prev.Tracks
}

// logSkippedWalkDirs 记录被跳过的子目录，区分未授权软链、设计内跳过与读取失败。
func logSkippedWalkDirs(skipped []skippedDir, logf func(level, msg string)) {
	if len(skipped) == 0 {
		return
	}
	logf("WARN", fmt.Sprintf("Scan skipped %d subdirectories/files (records under skipped paths are preserved): ", len(skipped)))
	for _, sk := range skipped {
		switch {
		case sk.unauthorized:
			logf("WARN", "  unauthorized symlink directory skipped (target not in music dirs or allowed_symlink_dirs): "+sk.path)
		case sk.benign:
			logf("WARN", "  skipped by design: "+sk.path+"："+sk.err)
		default:
			logf("WARN", "  inaccessible; skipped: "+sk.path+"："+sk.err)
		}
	}
}

func scanLibraryIn(cfg Config, prev *model.Library, full bool, roots []string, progress ProgressFunc, shouldStop func() bool, deferCoverFlush bool, withCheckpoint bool, logf func(level, msg string)) (res ScanResult) {
	started := time.Now()
	defer func() { recordScanRuntime(res, time.Since(started)) }()
	if logf == nil {
		logf = logFallback
	}
	// 先把根统一到配置里的规范主根，并去掉嵌套/别名重复：
	// 全库扫描和 watch 增量都经过这里，TrackID 不能因调用方传的目录顺序而漂移。
	roots = CanonicalRoots(cfg, roots)
	// 只让本次扫描覆盖到的根目录缓存失效：局部 watch 扫描不能把全库封面
	// 查找缓存和负缓存一起清空，随后 walker 会把本次根内的命中重新预热。
	CoverClearRoots(roots)
	dis := newWalker(cfg, shouldStop).Discover(roots)
	total := len(dis.audio)
	if progress != nil {
		progress(0, total, Progress{
			Text:   fmt.Sprintf("已发现 %d 个音频 / %d 个歌词", total, len(dis.lrc)),
			Code:   "scan_discovered",
			Params: map[string]any{"n": total, "lrc": len(dis.lrc)},
		})
	}
	prevTracks := prevTrackIndex(prev)
	ctx := &scanCtx{logf: logf}
	// 每次扫描独占一份 stat 缓存：监控扫描与全量扫描并发时不能共享旧 FileInfo，
	// 否则后启动的一轮可能复用上一轮留下的旧签名而漏掉已变更文件。
	memo := newStatMemo(4096)
	ctx.analyzer = newTrackAnalyzer(cfg, full, prevTracks,
		legacyAliasTracks(cfg, dis.roots, prevTracks), nil,
		newEmbeddedCoverSession(), newMemBudget(scanMemoryBudgetBytes), ctx.markAssignDirty, memo)
	ctx.analyzer.logf = logf
	ctx.usePairing(pairer{}.Pair(dis.audio, dis.lrc))
	if withCheckpoint {
		ctx.setupCheckpoint(cfg, full, dis.roots, dis.audio, total, progress)
	}

	// 子目录不可访问：直接跳过，逐条把路径和原因写进日志，让用户自己看到
	// 是哪几个目录需要修权限。不再因为个别目录读不了就拦住整个曲库更新。
	logSkippedWalkDirs(dis.skipped, logf)

	tracks, aliasCarried, stopped := ctx.runPool(dis.audio, total, progress, shouldStop)
	if ctx.cp != nil {
		ctx.cp.flushNow()
	}
	if stopped {
		dis.stopped = true
	}
	return newScanWriter(full, deferCoverFlush).Write(writerInput{
		Tracks:       tracks,
		Dirty:        ctx.assignDirty,
		discovery:    dis,
		UsedLrc:      ctx.usedLrc,
		AliasCarried: aliasCarried,
		Covers:       ctx.analyzer.covers,
		ShouldStop:   shouldStop,
	})
}

// scanJob 是一首曲目在并发池里的输入与产出。
type scanJob struct {
	idx       int
	path      string
	rec       model.Track
	aliasFrom string
}

// scanCtx 是扫描编排上下文：断点、进度、别名记账和 dirty 集合。
// 单曲解析的输入在 trackAnalyzer 里，池状态在 scanPool 里。
type scanCtx struct {
	analyzer *trackAnalyzer
	usedLrc  map[string]bool
	resume   map[string]resumedScanTrack
	cp       *scanCheckpoint
	// logf 是本次扫描注入的日志钩子（带任务 ID）；为 nil 时回退包级 Logf。
	logf func(level, msg string)
	// assignDirty 记录「专辑归组字段被重新推断过」的曲目。复用曲目（签名未变）
	// 也会因为别名表、地区规则或同专辑新增曲目而改变 artist_id / album_id /
	// album_artist，这些变化不在 status/issues 里，必须单独标脏才会落盘。
	// 旧签名迁移也会在 worker 里标脏，并发写必须加锁。
	assignMu    sync.Mutex
	assignDirty map[string]bool
}

// usePairing 把配对结果挂到扫描上下文；发现阶段与解析阶段只通过这个值交接。
func (c *scanCtx) usePairing(p pairing) {
	c.analyzer.pair = p.LrcByAudio
	c.usedLrc = p.UsedLrc
}

// markAssignDirty 由 assignAlbumArtists 回调，登记归组字段发生变化的曲目。
// 专辑归组字段的重算不在收尾判定里，复用曲目换了 album_artist / album_id
// 也必须单独标脏，否则扫描结果对了但库不更新。
func (c *scanCtx) markAssignDirty(id string) {
	if id == "" {
		return
	}
	c.assignMu.Lock()
	defer c.assignMu.Unlock()
	if c.assignDirty == nil {
		c.assignDirty = map[string]bool{}
	}
	c.assignDirty[id] = true
}

// runPool 起 worker 池解析全部音频，返回曲目与别名迁移表；stopped 供调用方合并。
func (c *scanCtx) runPool(audio []string, total int, progress ProgressFunc, shouldStop func() bool) ([]model.Track, map[string]string, bool) {
	// 逐曲目处理期间复用 stat：一首会在内存预算、签名、mtime、歌词签名里反复
	// 查同一个文件。缓存挂在本次扫描的 analyzer 上，发现阶段刻意不开，保证每首
	// 签名取自处理时刻；并发扫描各有各的缓存。
	tracks, pending, aliasCarried := c.initResumePool(audio, total)
	// 节流器整次扫描共用一个：所有 worker 抢同一个令牌桶，合计每秒放行的
	// 曲目数才是档位里那个值。全速档 limiter 为 nil，worker 里零开销。
	// 进程降权不在这里做：它要盖住收尾判重和写库，由任务层整体 defer。
	pace, paceCtx, stopPace := startScanPool(c.analyzer.cfg, shouldStop)
	defer stopPace()
	paceStarted := time.Now()
	pool := newScanPool(c.analyzer, c.analyzer.budget, shouldStop, scanWorkerCount(c.analyzer.cfg), pace, paceCtx)
	pool.logf = c.logf
	count := len(tracks)
	pool.Run(pending, func(j scanJob) {
		if count >= total {
			// 收满后仍有结果（总数估计偏小，或断点恢复比预期多）：不再入账，
			// 但必须把通道读干，否则 worker 会卡在发送上永不返回、goroutine 泄漏。
			return
		}
		count++
		if j.rec.ID != "" {
			tracks = append(tracks, j.rec)
			if c.cp != nil {
				c.cp.record(j.path, j.rec, j.aliasFrom)
			}
			if j.aliasFrom != "" {
				aliasCarried[j.rec.ID] = j.aliasFrom
			}
		}
		if progress != nil {
			progress(count, total, Progress{Text: filepath.Base(j.path)})
		}
	})
	// 只有「收结果」和「标专辑艺人」之后的状态才算数：取消标记是单调的，
	// 前面再读一次也只会拿到同一个 false。
	assignAlbumArtistsMark(tracks, c.markAssignDirty)
	stopped := shouldStop != nil && shouldStop()
	if pool.Incomplete() {
		// 有 worker 或喂料崩过：结果缺曲目，按「未完成」返回，任务层不会提交。
		scanLogf(c.logf, "ERROR", "扫描池有 goroutine 异常退出，本次扫描结果不完整，放弃提交")
		stopped = true
	}
	if c.analyzer.panicked.Load() {
		// process 内部 recover 了单曲解析 panic：虽然扫描池继续跑完，但结果已缺曲/不可信。
		scanLogf(c.logf, "ERROR", "扫描期间有曲目解析异常，本次扫描结果不完整，放弃提交")
		stopped = true
	}
	if line := pace.summary(len(tracks), time.Since(paceStarted)); line != "" {
		scanLogf(c.logf, "INFO", line)
	}
	return tracks, aliasCarried, stopped
}

// initResumePool 把断点恢复的曲目先放进结果，其余文件留给 worker 池处理。
func (c *scanCtx) initResumePool(audio []string, total int) ([]model.Track, []string, map[string]string) {
	tracks := make([]model.Track, 0, total)
	aliasCarried := map[string]string{}
	pending := make([]string, 0, len(audio))
	for _, a := range audio {
		if rt, ok := c.resume[a]; ok {
			tracks = append(tracks, rt.rec)
			if rt.aliasFrom != "" {
				aliasCarried[rt.rec.ID] = rt.aliasFrom
			}
			continue
		}
		pending = append(pending, a)
	}
	return tracks, pending, aliasCarried
}
