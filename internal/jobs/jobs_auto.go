package jobs

// 全自动整理管线的阶段实现：扫描/选片 → 专辑匹配 → 纯音乐占位 → 补歌词
// → 本地修复 → 统一格式 → 标签封面 → 收尾汇总。
//
// 拆分原则：阶段之间只共享 autoRun 里的字段（计数、source、cfg、选项），
// 每个阶段自己负责取消判断并返回「是否继续」。取消时统一走 cancel()，
// 它带出已完成数量并释放槽位，前端不会只看到一个空洞的「已取消」。

import (
	"sync/atomic"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

type autoRun struct {
	j        *Job
	req      core.Obj
	cfg      core.Obj
	cfgDone  func()
	lyricOpt core.LyricWriteOptions

	full     bool
	albumIDs []string
	trackIDs []string
	scoped   bool
	dryRun   bool

	doDownload     bool
	doLocalFix     bool
	doTagFix       bool
	doAlbumMatch   bool
	doInstrumental bool

	ownedPaths map[string]bool
	ownedErr   error

	source      []core.Obj
	snap        core.Obj
	scanStarted int64

	instrumentalDone int
	saveFailed       int
	got              int
	axisGot          int
	plannedDownload  int
	downloadFailed   int
	fixed            int
	formatted        int
	tagged           int
	covers           int
	albumResolved    int
	albumFailed      int

	slotsReleased atomic.Bool
}

func newAutoRun(j *Job, req core.Obj) *autoRun {
	a := &autoRun{
		j:              j,
		req:            req,
		full:           boolReq(req, "full", false),
		albumIDs:       parseStringList(req["album_ids"]),
		trackIDs:       parseStringList(req["ids"]),
		dryRun:         boolReq(req, "dry_run", false),
		doDownload:     boolReq(req, "download", true),
		doLocalFix:     boolReq(req, "local_fix", true),
		doTagFix:       boolReq(req, "tag_fix", store.CfgBool(store.LoadConfig(), "tag_write")),
		doAlbumMatch:   boolReq(req, "album_match", true),
		doInstrumental: boolReq(req, "instrumental", true),
	}
	a.scoped = len(a.albumIDs) > 0 || len(a.trackIDs) > 0
	return a
}

// releaseSlots 幂等：正常完成/取消会提前释放槽位让自动刮削接上，
// defer 不能再次无条件 Store(false)，否则会清掉后来任务持有的槽位。
func (a *autoRun) releaseSlots() {
	if a.slotsReleased.CompareAndSwap(false, true) {
		a.j.ReleaseQueuedSlots()
	}
}

func (a *autoRun) closeConfig() {
	if a.cfgDone != nil {
		a.cfgDone()
	}
}

func (a *autoRun) prepare() {
	a.cfg, a.cfgDone = jobConfig(a.j)
	// 自动整理落位的曲目：路径由整理决定，自动流程只补歌词，不写标签、不改名。
	a.ownedPaths, a.ownedErr = organizeOwnedPaths()
	if a.ownedErr != nil {
		// 账本读不出时无法判断哪些路径由整理决定：自动改名一律跳过。
		// 以前这里返回空集合，护栏静默失效，整理好的目录会被按标签重排冲掉。
		Logf("WARN", "Intake ledger unavailable; skipping all automatic renames: "+a.ownedErr.Error())
	}
	a.lyricOpt = core.LyricOptionsFromReq(a.req)
	a.cfg["bi"] = a.lyricOpt.Bi
	if _, ok := a.req["fill_meta"].(bool); !ok {
		a.lyricOpt.FillMeta = true
	}
}

func (a *autoRun) inScope(t core.Obj) bool {
	if len(a.albumIDs) > 0 && core.Contains(a.albumIDs, core.Str(t["album_id"])) {
		return true
	}
	if len(a.trackIDs) > 0 && core.Contains(a.trackIDs, core.Str(t["id"])) {
		return true
	}
	return len(a.albumIDs) == 0 && len(a.trackIDs) == 0
}

// refreshSource 非预检模式在扫描/占位写入之后重新读取当前曲库，避免继续用
// 进入任务时的旧快照做下载/修复判断：用户在本任务运行期间打的纯音乐、
// 人工处理或新写入的歌词，必须立刻影响后续阶段，不能被旧快照覆盖。
func (a *autoRun) refreshSource() {
	if a.dryRun {
		return
	}
	fresh := library.Tracks.List()
	if a.scoped {
		keep := make([]core.Obj, 0, len(fresh))
		for _, t := range fresh {
			if a.inScope(t) {
				keep = append(keep, t)
			}
		}
		a.source = keep
		return
	}
	a.source = fresh
}

func (a *autoRun) getRec(id string) core.Obj {
	if !a.dryRun {
		// 非预检模式只读当前曲库。改名/换路径后不能再用进入任务时的旧的
		// tmap，否则后续「统一格式」「标签」会按旧 ID/旧路径操作。
		return library.Tracks.Get(id)
	}
	if t, ok := a.recordMap()[id]; ok {
		return t
	}
	return nil
}

// recordMap 是进入任务时的曲目索引，只有预检模式会用到。
func (a *autoRun) recordMap() map[string]core.Obj {
	m := make(map[string]core.Obj, len(a.source))
	for _, t := range a.source {
		m[core.Str(t["id"])] = t
	}
	return m
}

func (a *autoRun) stopped() bool { return a.j.Cancelled() }

// cancel 取消时也要保留已经完成的数量，前端不能只看到一个空洞的「已取消」。
func (a *autoRun) cancel() {
	scopeTracks := 0
	for _, t := range a.source {
		if a.inScope(t) {
			scopeTracks++
		}
	}
	a.j.SetSummary(core.Obj{
		"tracks": scopeTracks, "downloaded": a.got, "axis_downloaded": a.axisGot,
		"planned_download": a.plannedDownload, "fixed": a.fixed, "formatted": a.formatted,
		"instrumental": a.instrumentalDone, "album_resolved": a.albumResolved,
		"album_failed": a.albumFailed, "tagged": a.tagged, "covers": a.covers,
		"download_failed": a.downloadFailed,
		"save_failed":     a.saveFailed, "dry_run": a.dryRun, "cancelled": true,
	})
	a.j.EmitEvent(EventStage, "auto_cancelled", "自动整理已取消",
		core.Obj{"tracks": scopeTracks, "lyrics": a.got, "fixed": a.fixed, "formatted": a.formatted})
	a.releaseSlots()
	a.j.SetStatus("cancelled")
}

// ---------------- 选片 / 扫描 ----------------
