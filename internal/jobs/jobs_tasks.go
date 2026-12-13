package jobs

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/match"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// EmptyScanBlocked 判断本次扫描是否该被「空扫描保护」拦下：一首都没扫到、
// 但原曲库非空，通常意味着挂载空 / 排除规则过严 / 存储池内容未同步，
// 此时绝不能用空结果替换整库，否则曲目、人工标记与歌词关联全部丢失。
func EmptyScanBlocked(found, previous int) bool {
	return found == 0 && previous > 0
}

// SuspiciousEmptyRoots 找出「上次有曲目、本次却一首都没有」的音乐根。
// NAS 存储池掉线时挂载点可能仍是可读的空目录，不会进入 BadRoots；这种根下
// 的旧记录必须保留，不能当成用户已经删除全部文件。普通子目录不在此列，
// 由调用方只传本次完整覆盖的顶层音乐根，避免局部增量扫描误判整根为空。
func SuspiciousEmptyRoots(roots []string, prevTracks core.Obj, scanned []core.Obj, badRoots []string) []string {
	candidates := WatchRemovalRoots(roots, badRoots)
	if len(candidates) == 0 || len(prevTracks) == 0 {
		return nil
	}
	previous := make(map[string]int, len(candidates))
	current := make(map[string]int, len(candidates))
	for _, tv := range prevTracks {
		t, _ := tv.(core.Obj)
		if t == nil {
			continue
		}
		path := core.Str(t["path"])
		for _, root := range candidates {
			if UnderSkippedPath(path, []string{root}) {
				previous[root]++
			}
		}
	}
	for _, t := range scanned {
		path := core.Str(t["path"])
		for _, root := range candidates {
			if UnderSkippedPath(path, []string{root}) {
				current[root]++
			}
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, root := range candidates {
		key := filepath.Clean(root)
		if !seen[key] && previous[root] > 0 && current[root] == 0 {
			out = append(out, root)
			seen[key] = true
		}
	}
	return out
}

// SuspiciousEmptyRootsWithAliases 是 SuspiciousEmptyRoots 的别名感知版本：
// 旧库可能把同一真实目录记在软链路径下，判断「上次有曲目、本次为空」时必须
// 同时统计这些别名；本次扫描结果仍按规范主根统计，避免别名导致永远非空。
func SuspiciousEmptyRootsWithAliases(cfg core.Obj, roots []string, prevTracks core.Obj, scanned []core.Obj, badRoots []string) []string {
	candidates := WatchRemovalRoots(roots, badRoots)
	if len(candidates) == 0 || len(prevTracks) == 0 {
		return nil
	}
	previous := make(map[string]int, len(candidates))
	current := make(map[string]int, len(candidates))
	prevRoots := make(map[string][]string, len(candidates))
	for _, root := range candidates {
		prevRoots[root] = scan.AliasRoots(cfg, []string{root})
	}
	for _, tv := range prevTracks {
		t, _ := tv.(core.Obj)
		if t == nil {
			continue
		}
		path := core.Str(t["path"])
		for _, root := range candidates {
			for _, pr := range prevRoots[root] {
				if UnderSkippedPath(path, []string{pr}) {
					previous[root]++
					break
				}
			}
		}
	}
	for _, t := range scanned {
		path := core.Str(t["path"])
		for _, root := range candidates {
			if UnderSkippedPath(path, []string{root}) {
				current[root]++
			}
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, root := range candidates {
		key := filepath.Clean(root)
		if !seen[key] && previous[root] > 0 && current[root] == 0 {
			out = append(out, root)
			seen[key] = true
		}
	}
	return out
}

// CanonicalTopRoots 把配置根整理成空根保护使用的候选路径：普通嵌套子根
// 保留自己的路径，便于发现「某个子根变空」；软链别名映射到主根，避免拿
// 别名路径和本次扫描结果比较时永远判空。
func CanonicalTopRoots(cfg core.Obj, roots []string) []string {
	out := make([]string, 0, len(roots))
	seen := map[string]bool{}
	add := func(p string) {
		clean := filepath.Clean(p)
		if clean == "" || seen[clean] {
			return
		}
		seen[clean] = true
		out = append(out, clean)
	}
	for _, root := range roots {
		candidate := filepath.Clean(root)
		canonical := scan.CanonicalRoots(cfg, []string{root})
		if len(canonical) == 1 && !UnderSkippedPath(candidate, canonical) {
			candidate = canonical[0]
		}
		add(candidate)
	}
	return out
}

// PreserveSkippedRecords 把先前记录中「路径落在本次跳过目录下、且新扫描结果
// 里没有」的曲目复制回 tmap，返回保留条数。跳过的目录读不了不代表文件没了。
func PreserveSkippedRecords(prev, tmap map[string]interface{}, skipped []string) int {
	kept := 0
	for id, tv := range prev {
		if _, ok := tmap[id]; ok {
			continue
		}
		ct, _ := tv.(core.Obj)
		if ct == nil || !UnderSkippedPath(core.Str(ct["path"]), skipped) {
			continue
		}
		tmap[id] = core.CopyObj(ct)
		kept++
	}
	return kept
}

func UnderSkippedPath(path string, skipped []string) bool {
	return scan.UnderSkipped(path, skipped)
}

// MergeScanWithCurrent 在扫描结果落盘前，把扫描期间用户通过 HTTP 做的手工
// 修改合并进新曲库。扫描本身耗时，如果直接整库替换，这段时间内保存的专辑
// 匹配、人工标记、核对结论会被扫描开始时的旧快照覆盖。
//
// 这个版本保留给测试和没有预取文件状态的调用方：路径判断会直接 stat。
// 生产扫描走 MergeScanWithCurrentFiles，文件存在性在写锁外预取。
func MergeScanWithCurrent(cur, next core.Obj, startedAt int64) {
	MergeScanWithCurrentFiles(cur, next, startedAt, nil)
}

// MergeScanWithCurrentFiles 与上一版本相同，但 current 侧歌词路径是否存在由
// precomputed 提供。ReplaceDBWithMerge 在写锁内调用本函数，NAS 上逐首 stat
// 会卡住 /api/status 和列表读取，所以生产扫描必须在拿锁前把路径状态查好。
func MergeScanWithCurrentFiles(cur, next core.Obj, startedAt int64, fileExists map[string]bool) {
	curTracks := store.DbTracks(cur)
	nextTracks := store.DbTracks(next)
	// 旧库 cover_embedded 存 base64 膨胀 JSON；合并结果里一律不带（封面数据已在
	// scan.FlushEmbeddedCovers 落地文件，track 只保留 cover_embedded_path），避免
	// Marshal 峰值内存爆高（已知用户 8GB+）。
	//
	// 只清理 next：cur 是「当前库」的活对象，也是差集计算的旧值，一个字节都不能
	// 改。以前连 cur 一起清，等于把 prev 也改成「没有 cover_embedded」，diffDB 就
	// 认为该行没变化，SQLite 里的旧封面字段永远清不掉；写盘失败时内存也已经被
	// 提前改过，违反「失败不改内存」。
	for id, v := range nextTracks {
		if o, ok := v.(core.Obj); ok {
			if _, has := o["cover_embedded"]; has {
				c := core.CopyObj(o)
				delete(c, "cover_embedded")
				nextTracks[id] = c
			}
		}
	}
	for id, nv := range nextTracks {
		nt, ok := nv.(core.Obj)
		if !ok {
			continue
		}
		ct, ok := curTracks[id].(core.Obj)
		if !ok {
			continue
		}
		// 这些字段代表人工/后台对曲目状态的补充，扫描不应覆盖。
		for _, k := range []string{
			"manual", "perfect", "instrumental", "instrumental_by", "flags_at",
			"notbilingual", "verify", "compare", "lyric_review", "fixed_actions",
			"auto_sig", "auto_at", "auto_try", "auto_try_sig", "edited_at", "prev_id",
		} {
			if v, exists := ct[k]; exists {
				nt[k] = v
			} else {
				delete(nt, k)
			}
		}
		// 扫描期间新写入的 .lrc 不能因为扫描枚举发生在它创建之前就被判成缺失。
		// 但扫描也可能发现了当前记录还没登记的歌词文件，所以谁优先要看当前记录
		// 是否在扫描开始后真的被歌词写入动作更新过：更新过则当前路径优先，
		// 否则让扫描结果里的现存路径优先，最后才回退到当前路径。
		lp := core.Str(ct["lrc_path"])
		np := core.Str(nt["lrc_path"])
		if lp != "" && lp != np {
			// fileExists 由扫描任务在写锁外预查；nil 时保留旧行为（直接 stat），
			// 仅用于测试。预查表里没有的当前路径，只有扫描开始后被编辑过才认为
			// 存在：这类路径是快照之后新写入的，不能再回锁内补 stat。
			curExists := false
			if fileExists != nil {
				if v, ok := fileExists[lp]; ok {
					curExists = v
				} else {
					curExists = int64(core.NumOr(ct["edited_at"], 0)) >= startedAt
				}
			} else {
				curExists = regularFileExists(lp)
			}
			keepCurrent := curExists && int64(core.NumOr(ct["edited_at"], 0)) >= startedAt
			if !keepCurrent {
				if np != "" {
					nextExists := true
					if fileExists != nil {
						if v, ok := fileExists[np]; ok {
							nextExists = v
						}
					} else {
						nextExists = regularFileExists(np)
					}
					if !nextExists && curExists {
						keepCurrent = true
					}
				} else if curExists {
					keepCurrent = true
				}
			}
			if keepCurrent {
				nt["lrc_path"] = lp
				nt["lrc_name"] = core.LrcNameOf(lp)
			}
		}
		// 用户在扫描开始后做过标记/核对，当前状态比扫描快照新，连同问题列表一起保留。
		if trackTouchedSince(ct, startedAt) {
			for _, k := range []string{"status", "issue_count", "issues"} {
				if v, exists := ct[k]; exists {
					nt[k] = v
				} else {
					delete(nt, k)
				}
			}
		}
		// 文件在扫描开始后被当前任务改写并复检时，当前记录的标签、封面、
		// 签名和歌词状态整体比旧扫描结果新，不能只保留少数字段。
		if int64(core.NumOr(ct["edited_at"], 0)) >= startedAt {
			keepWhole := true
			if lp, np := core.Str(ct["lrc_path"]), core.Str(nt["lrc_path"]); lp != "" && lp != np {
				if fileExists != nil {
					if exists, checked := fileExists[lp]; checked && !exists {
						keepWhole = false
					}
				} else if !regularFileExists(lp) {
					keepWhole = false
				}
			}
			if keepWhole {
				nextTracks[id] = CopyObj(ct)
			}
		}
	}
	// 扫描期间改名后的新 ID 不在扫描结果里，必须保留当前新记录；旧路径
	// 已不存在时删除对应旧 ID，避免同一次改名变成两份曲目。
	//
	// 但「任务碰过 + 文件不存在」也可能是扫描期间被别的任务删掉的幽灵。
	// 判据是「扫描结果里是否有一条即将因路径不存在被删掉的同名新记录」：
	// 改名必然一进一出；纯粹消失的旧记录没有配对者，不该补录。
	missingNew := false
	for id, nv := range nextTracks {
		if _, exists := curTracks[id]; exists {
			continue
		}
		nt, ok := nv.(core.Obj)
		if !ok {
			continue
		}
		p := core.Str(nt["path"])
		exists := true
		if fileExists != nil {
			if v, checked := fileExists[p]; checked {
				exists = v
			}
		} else {
			exists = regularFileExists(p)
		}
		if !exists {
			missingNew = true
			break
		}
	}
	for id, cv := range curTracks {
		ct, ok := cv.(core.Obj)
		if !ok || !trackTouchedSince(ct, startedAt) {
			continue
		}
		if _, exists := nextTracks[id]; !exists {
			// 任务碰过的记录不一定是「改名后的新记录」：也可能是扫描期间被
			// 改写、但文件已被别的进程删掉的幽灵。文件不在了就不补录，
			// 免得它留到下次扫描、把 removed 统计压成 0。
			// 带 prev_id 的才是改名产生的新记录，路径一定有对应文件；
			// 其余没有 prev_id 的必须确认文件真的在，才补录。
			if p := core.Str(ct["path"]); p != "" && core.Str(ct["prev_id"]) == "" {
				ok := false
				if fileExists != nil {
					if v, checked := fileExists[p]; checked {
						ok = v
					} else {
						ok = regularFileExists(p)
					}
				} else {
					ok = regularFileExists(p)
				}
				if !ok && !missingNew {
					continue
				}
			}
			nextTracks[id] = CopyObj(ct)
		}
	}
	// 合并过程中会把当前记录整份复制进来（改名/扫描后改写/keepWhole），
	// 这些副本同样可能带回 cover_embedded，收尾时统一清掉。
	for id, v := range nextTracks {
		if o, ok := v.(core.Obj); ok {
			if _, has := o["cover_embedded"]; has {
				c := core.CopyObj(o)
				delete(c, "cover_embedded")
				nextTracks[id] = c
			}
		}
	}
	for id, nv := range nextTracks {
		if _, exists := curTracks[id]; exists {
			continue
		}
		nt, ok := nv.(core.Obj)
		if !ok {
			continue
		}
		path := core.Str(nt["path"])
		exists := true
		if fileExists != nil {
			if v, checked := fileExists[path]; checked {
				exists = v
			}
		} else {
			exists = regularFileExists(path)
		}
		if !exists {
			delete(nextTracks, id)
		}
	}
	// 专辑元数据按键合并：扫描快照里的老值不能被写回，当前库里的手工匹配优先。
	curAlbums, _ := cur["albums"].(core.Obj)
	if len(curAlbums) == 0 {
		if legacy, ok := cur["album_meta"].(core.Obj); ok && len(legacy) > 0 {
			curAlbums = legacy
		}
	}
	nextAlbums, _ := next["albums"].(core.Obj)
	if nextAlbums == nil {
		nextAlbums = core.Obj{}
	}
	for k, v := range curAlbums {
		nextAlbums[k] = v
	}
	next["albums"] = nextAlbums
}

func trackTouchedSince(rec core.Obj, since int64) bool {
	if since <= 0 {
		return false
	}
	if int64(core.NumOr(rec["flags_at"], 0)) >= since || int64(core.NumOr(rec["edited_at"], 0)) >= since {
		return true
	}
	for _, k := range []string{"verify", "compare"} {
		if v, ok := rec[k].(core.Obj); ok && int64(core.NumOr(v["at"], 0)) >= since {
			return true
		}
	}
	return false
}

func regularFileExists(path string) bool {
	if path == "" {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

// LrcPathExists 在写锁外为“路径发生变化”的曲目预查歌词文件是否存在。
// ReplaceDBWithMerge 的合并回调持写锁运行，不能在回调里逐首 stat NAS 路径。
//
// 只查 lp != np 的曲目：路径没变时合并逻辑根本不会读取预查表，全量 stat
// 会让增量扫描凭空多出约 2N 次 NAS I/O。cancelled 在每个路径检查前调用，
// 用户取消后不再继续把几千次 stat 跑完。
func LrcPathExists(snap core.Obj, extra core.Obj, cancelled func() bool) (map[string]bool, bool) {
	out := map[string]bool{}
	if extra == nil {
		return out, true
	}
	curTracks := store.DbTracks(snap)
	nextTracks := store.DbTracks(extra)
	check := func(p string) bool {
		if p == "" {
			return true
		}
		if cancelled != nil && cancelled() {
			return false
		}
		if _, seen := out[p]; !seen {
			out[p] = regularFileExists(p)
		}
		return true
	}
	for id, nv := range nextTracks {
		nt, ok := nv.(core.Obj)
		if !ok {
			continue
		}
		ct, ok := curTracks[id].(core.Obj)
		if !ok {
			// 当前库已没有旧 ID，可能是扫描期间改名或文件被删除；
			// 预查旧音频路径供合并阶段区分，避免旧记录复活。
			if !check(core.Str(nt["path"])) {
				return nil, false
			}
			continue
		}
		lp := core.Str(ct["lrc_path"])
		np := core.Str(nt["lrc_path"])
		if lp == "" || lp == np {
			continue
		}
		if !check(lp) {
			return nil, false
		}
		if !check(np) {
			return nil, false
		}
	}
	return out, true
}

// jobConfig 把该任务的取消上下文挂到本次任务专用的 cfg 浅克隆上。
// 任务内所有歌词源 HTTP 请求会在取消时立刻中断；返回的清理函数注销注册表。
func jobConfig(j *Job) (core.Obj, func()) {
	cfg := store.LoadConfig()
	if j == nil {
		return cfg, func() {}
	}
	return provider.WithCtx(cfg, j.Context())
}

// ScanJobBusy 是扫描槽位的原子占位。原先 /api/scan 先 activeByKind 再
// StartScan，两个并发请求可以同时通过检查；自动刮削也有同样的检查-提交间隙。
// StartScan 用 CAS 抢槽位，抢不到直接返回 nil，保证同一时刻只有一个扫描
// 任务（包括排队中的扫描）占用队列，调用方按 nil 返回 409/跳过本轮。
var ScanJobBusy atomic.Bool

// AutoJobBusy 保证同一时刻只有一个全自动任务。全自动也会占扫描槽位，
// 因此它与扫描、其它全自动任务互斥，避免并行扫描/并行写同一批 .lrc。
var AutoJobBusy atomic.Bool

// DownloadJobBusy 保证同一时刻只有一个下载任务。多个下载任务并发命中同一
// 曲目会重复检索/写盘，后完成者可能用低分候选覆盖刚写入的歌词；该槽位独立于
// 扫描/全自动，不会阻塞队列中其他类型的任务。
var DownloadJobBusy atomic.Bool

// FixJobBusy 保证同一时刻只有一个修复任务。文件级 LockPath 只保证同一物理
// 路径串行：重命名音频会改路径，锁键随之变化，锁不住两个修复之间的「计划
// 过期」竞态（对旧路径写失败 / 写到改名前的文件）；且并发修复的进度、统计、
// 日志互相穿插覆盖（见 jobs_retry.go 的说明）。修复是人工触发的低频写盘
// 操作，串行化只损失几乎用不到的并行吞吐，换来确定的执行语义与一半的 IO 峰值。
var FixJobBusy atomic.Bool

func StartScan(prevDB core.Obj, full bool, title string, bi string) *Job {
	return StartScanWithHook(prevDB, full, title, bi, nil)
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

// StartScanWithHook 与 StartScan 相同，只是在抢到扫描槽位之后、任务真正起跑
// 之前同步执行 hook。
//
// 顺序要求：先确认槽位到手（抢不到时 StartScan 返回 nil，任务根本不会跑），
// 再做不可回滚的写操作。否则槽位被别的扫描/整理/全自动占着时数据已经改了、
// 任务却没起来。hook 在任务起跑前执行，扫描自己回写的记录不会被随后清掉。
func StartScanWithHook(prevDB core.Obj, full bool, title string, bi string, hook func()) *Job {
	_ = prevDB
	if !ScanJobBusy.CompareAndSwap(false, true) {
		return nil
	}
	if hook != nil {
		hook()
	}
	j := NewJob(core.OrDefault(title, "扫描曲库"), "scan")
	j.HoldsScanSlot.Store(true)
	return Default.Submit(j, func(j *Job) {
		// 槽位释放必须幂等：完成时为了让自动刮削立刻接上会提前释放一次，
		// defer 还会再执行；若无条件 Store(false)，旧任务会把刚被新扫描
		// 抢到的槽位再次清掉，导致第三个扫描并发进入。
		var slotReleased atomic.Bool
		releaseSlot := func() {
			if slotReleased.CompareAndSwap(false, true) {
				j.ReleaseQueuedSlots()
			}
		}
		defer releaseSlot()
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		if m := core.NormalizeBiMode(bi); m != "std" {
			cfg["bi"] = m
		}
		dirs := store.MusicDirs(cfg)
		if len(dirs) == 0 {
			j.LogC("warn", "还没有配置音乐目录：请到「设置 → 音乐目录」添加，或在飞牛「系统设置 → 应用 → 乐库医生 → 访问权限」里授予曲库目录", "no_music_dirs")
			j.SetSummary(core.Obj{"warning": "尚未配置音乐目录"})
			j.SetStage("完成", "尚未配置音乐目录")
			j.SetStatus("done")
			return
		}
		scanStarted := time.Now().Unix()
		// 扫描只需要读：根目录读不了就中止，别等枚举到一半才发现，
		// 也避免把「临时离线」当成「曲目全被删除」。
		if err := store.CheckMusicRoots(dirs, false); err != nil {
			msg := "音乐目录不可读取，扫描已中止：" + err.Error()
			// 具体目录单独给结构化参数：detail 是中文诊断，英文界面会走兜底文案，
			// 只留 detail 的话用户看不到到底是哪个目录读不了。
			params := core.Obj{"roots": strings.Join(dirs, ", "), "detail": err.Error()}
			j.LogP("error", msg, "scan_roots_unreadable", params)
			j.SetSummary(core.Obj{"error": msg})
			j.SetStageC("失败", "音乐目录不可读取", "scan_roots_unreadable", params)
			j.SetStatus("error")
			return
		}
		snap := dbSnapshot()
		j.SetStage("扫描", "正在发现音频与歌词…")
		if full {
			j.LogC("info", "全量模式：忽略曲库缓存，逐首重新读取标签与歌词", "scan_full_mode")
		} else {
			j.LogC("info", "增量模式：音频与歌词都没改动的曲目沿用上次结论", "scan_incremental_mode")
		}
		res := scan.ScanLibraryDeferred(cfg, snap, full, func(i, total int, p scan.Progress) {
			if total > 0 {
				j.SetTotal(total)
			}
			tickScanProgress(j, i, p)
			if i%10 == 0 {
				// 阶段消息与进度共用同一段文案：带 code 的（发现数量这类
				// 固定句式）必须走 SetStageC，否则英文界面会回退中文。
				if p.Code != "" {
					j.SetStageC("检测", p.Text, p.Code, p.Params)
				} else {
					j.SetStage("检测", p.Text)
				}
			}
		}, j.Cancelled)
		defer res.ReleaseEmbeddedCovers()
		if j.Cancelled() || res.Stopped {
			j.LogC("warn", "扫描已取消，曲库未改动", "scan_cancelled")
			j.SetStatus("cancelled")
			return
		}
		// 有音乐目录不可访问时，本次结果是残缺的：绝不能用它整库替换，
		// 否则挂载点/存储池临时离线会把该目录下所有曲目从曲库删掉。
		if len(res.BadRoots) > 0 {
			j.LogP("error", "以下音乐目录不可访问，已停止，曲库未改动："+strings.Join(res.BadRoots, "；"),
				"scan_bad_roots", core.Obj{"roots": strings.Join(res.BadRoots, "; ")})
			j.SetSummary(core.Obj{"error": "音乐目录不可访问，曲库未改动", "bad_roots": res.BadRoots})
			j.SetStatus("error")
			return
		}
		db := core.Obj{"tracks": core.Obj{}}
		tmap := core.Obj{}
		prevTracks := store.DbTracks(snap)
		for _, t := range res.Tracks {
			tmap[core.Str(t["id"])] = t
		}
		if len(res.AliasCarried) > 0 {
			j.LogP("info", fmt.Sprintf("有 %d 首曲目原先记录在旧别名路径下，已改为当前音乐目录的路径，人工标记与核对结果已保留", len(res.AliasCarried)),
				"scan_alias_carried", core.Obj{"n": len(res.AliasCarried)})
		}
		// 空扫描保护必须排在下面所有 PreserveSkippedRecords 之前，并且按「本次
		// 真实扫到的曲目数」判断：保留逻辑会把旧记录复制回 tmap，用 len(tmap)
		// 判断会被旧记录掩盖，全库 0 首时保护就失效了（页面显示 0 首、曲库其实
		// 原样回写，也没有任何警告）。
		emptyRoots := SuspiciousEmptyRootsWithAliases(cfg, CanonicalTopRoots(cfg, dirs), prevTracks, res.Tracks, res.BadRoots)
		if EmptyScanBlocked(len(res.Tracks), len(prevTracks)) {
			// 空扫描也可能伴随大量跳过目录（整根不可读），完整清单同样要留存。
			SaveScanDiag(j.ID, j.Title, res.SkippedDirs, emptyRoots, res.BadRoots)
			j.LogP("warn", fmt.Sprintf("没有发现音频文件（曲库原有 %d 首）。为避免误清空曲库，本次结果未保存，曲库保持不变。请确认音乐目录路径是否正确、目录里是否真的有音乐文件、排除规则是否过严。", len(prevTracks)),
				"scan_no_audio_prev", core.Obj{"prev": len(prevTracks)})
			j.SetSummary(core.Obj{
				"warning": "未发现音频文件：曲库未改动", "found": 0, "previous": len(prevTracks),
				"empty_roots": emptyRoots,
				// 空扫描最常见的原因就是整根不可读，跳过清单必须一起给出来，
				// 否则前端没有「下载完整清单」入口，刚存下的诊断反而不可达。
				"skipped_count": len(res.SkippedDirs), "skipped_dirs": capSkippedDirs(res.SkippedDirs),
				"skipped_dirs_total": len(res.SkippedDirs),
			})
			j.SetStage("完成", "未发现音频文件 · 曲库未改动")
			releaseSlot()
			j.SetStatus("done")
			return
		}
		var skippedTop []string
		var skippedCount int
		if len(res.SkippedDirs) > 0 {
			skippedProtect := append(append([]string{}, res.SkippedDirs...), scan.AliasRoots(cfg, res.SkippedDirs)...)
			kept := PreserveSkippedRecords(prevTracks, tmap, skippedProtect)
			skippedCount = len(res.SkippedDirs)
			// 日志只打前 20 个，几千个不可读目录也不会撑爆一条日志；
			// 完整清单写进最终 summary，前端可以折叠或下载。
			if len(res.SkippedDirs) > 20 {
				skippedTop = res.SkippedDirs[:20]
			} else {
				skippedTop = res.SkippedDirs
			}
			j.LogP("warn", fmt.Sprintf("有 %d directories读取失败，这些目录下的旧记录已保留（Total %d 首）。前 20 个：%s",
				skippedCount, kept, strings.Join(skippedTop, "；")),
				"scan_dirs_skipped", core.Obj{"count": skippedCount, "kept": kept, "top": strings.Join(skippedTop, "; ")})
		}
		// 空目录本身可以是正常状态，但「上次有曲目、本次整根为 0」更像 NAS
		// 挂载点后的空目录。保留该根旧记录，其它正常根仍按本次结果更新。
		if len(emptyRoots) > 0 {
			kept := PreserveSkippedRecords(prevTracks, tmap, scan.AliasRoots(cfg, emptyRoots))
			j.LogP("warn", fmt.Sprintf("有 %d 个音乐根上次有曲目、本次扫到 0 首，已保留这些根下的 %d 首旧记录，防止空挂载点误删曲库：%s",
				len(emptyRoots), kept, strings.Join(emptyRoots, "；")),
				"scan_empty_roots", core.Obj{"count": len(emptyRoots), "kept": kept, "roots": strings.Join(emptyRoots, "; ")})
		}
		// scan.ScanLibrary 每次重建曲目对象；自动刮削基线必须跨扫描保留，否则每次扫描
		// 都会把整库当成“新增”重新处理。
		for id, tv := range tmap {
			t, _ := tv.(core.Obj)
			old, _ := prevTracks[id].(core.Obj)
			if t == nil || old == nil {
				continue
			}
			if v, ok := old["auto_sig"]; ok {
				t["auto_sig"] = v
			}
			if v, ok := old["auto_at"]; ok {
				t["auto_at"] = v
			}
			if v, ok := old["auto_try"]; ok {
				t["auto_try"] = v
			}
			if v, ok := old["auto_try_sig"]; ok {
				t["auto_try_sig"] = v
			}
		}
		removed := 0
		for id := range prevTracks {
			if _, ok := tmap[id]; !ok {
				removed++
			}
		}
		added := 0
		for id := range tmap {
			if _, ok := prevTracks[id]; !ok {
				added++
			}
		}
		db["tracks"] = tmap
		db["stats"] = res.Stats
		res.Stats["removed"] = removed
		db["orphans"] = res.Orphans
		// 专辑规范名沿用老库键 albums；Go 早期版本写过 album_meta，
		// dbSnapshot 现在会一并带出，albums 为空时用旧键兜底，避免升级后
		// 第一次扫描就把专辑规范名 / 平台匹配信息写成空 map。
		meta, _ := snap["albums"].(core.Obj)
		if len(meta) == 0 {
			if legacy, ok := snap["album_meta"].(core.Obj); ok && len(legacy) > 0 {
				meta = legacy
			}
		}
		if meta == nil {
			meta = core.Obj{}
		}
		db["albums"] = meta
		if len(tmap) == 0 {
			j.LogC("warn", "这次扫描没有发现音频文件：请确认音乐目录路径、排除规则与目录读取权限", "scan_no_audio")
		}
		db["updated"] = time.Now().Unix()
		// 先把路径发生变化的歌词在写锁外查完，再进写锁；合并回调里不再做 NAS stat。
		mergeFiles, prefetched := LrcPathExists(dbSnapshot(), db, j.Cancelled)
		if !prefetched {
			j.LogC("warn", "扫描已取消，曲库未改动", "scan_cancelled")
			j.SetStatus("cancelled")
			return
		}
		// 预查可能耗时；在提交写库前再检查一次取消，避免用户刚点取消时
		// 曲库仍被替换成扫描结果。
		if j.Cancelled() {
			j.LogC("warn", "扫描已取消，曲库未改动", "scan_cancelled")
			j.SetStatus("cancelled")
			return
		}
		replace := store.ReplaceDBWithMerge
		if full {
			// 只有用户显式点击完整扫描可以解除损坏保护；全自动即使 full 也不走此入口。
			replace = store.ReplaceDBWithMergeForFullScan
		}
		// 取消、坏根与空扫描都已在上面返回；确认进入提交路径后才写封面。
		res.FlushEmbeddedCovers()
		if err := replace(db, func(cur, next core.Obj) {
			MergeScanWithCurrentFiles(cur, next, scanStarted, mergeFiles)
		}); err != nil {
			j.LogP("error", "Failed to write the library: "+err.Error(),
				"scan_save_failed", core.Obj{"detail": err.Error()})
			j.SetStatus("error")
			return
		}
		// replace 成功后曲库里已经有 cover_hash 引用，GC 只会删「曲库没用到
		// 且长期未访问」的旧图。GC 挪到下面 SetStatus("done") 之后的后台执行：
		// NAS 慢盘上它可能耗时，不应拉长“扫描完成”的感知时间。
		scan.LibraryCache.Reset()
		scan.CoverClear()
		j.Tick(len(res.Tracks), "完成")
		scanCode := "scan_done"
		if full {
			scanCode = "scan_done_full"
		}
		j.SetStageC("完成", fmt.Sprintf("曲目 %d / 缺歌词 %d / 严重 %d / 警告 %d（重检 %d · 复用 %d%s）",
			len(res.Tracks), store.CfgInt(res.Stats, "missing"), store.CfgInt(res.Stats, "bad"), store.CfgInt(res.Stats, "warn"),
			store.CfgInt(res.Stats, "checked"), store.CfgInt(res.Stats, "reused"), map[bool]string{true: " · 全量", false: ""}[full]), scanCode,
			core.Obj{"tracks": len(res.Tracks), "missing": store.CfgInt(res.Stats, "missing"), "bad": store.CfgInt(res.Stats, "bad"), "warn": store.CfgInt(res.Stats, "warn"), "checked": store.CfgInt(res.Stats, "checked"), "reused": store.CfgInt(res.Stats, "reused")})
		// 前端任务条按 summary.reused / checked / full 展示，必须平铺返回，
		// 只塞在 stats 里页面读不到（之前完成时看起来“什么都没做”就是这里）。
		j.SetSummary(core.Obj{
			"tracks": len(res.Tracks), "stats": res.Stats, "orphans": len(res.Orphans),
			"reused": store.CfgInt(res.Stats, "reused"), "checked": store.CfgInt(res.Stats, "checked"),
			"added": added, "removed": removed, "instrumental": store.CfgInt(res.Stats, "instrumental"),
			"full": full, "dry_run": false,
			"cover_failed":  store.CfgInt(res.Stats, "cover_failed"),
			"skipped_count": skippedCount, "skipped_dirs": capSkippedDirs(res.SkippedDirs),
			"skipped_dirs_total": len(res.SkippedDirs), "empty_roots": emptyRoots,
		})
		// summary 只带前 200 条跳过目录，完整清单留给 /api/scan/skipped 下载。
		SaveScanDiag(j.ID, j.Title, res.SkippedDirs, emptyRoots, res.BadRoots)
		// 任务状态置 done 时自动刮削会立刻接着启动全自动；先释放扫描槽位，
		// 避免它看到 done 后抢不到槽位而白跳过一轮。releaseSlot 幂等，
		// defer 不会把之后新任务抢到的槽位清掉。
		releaseSlot()
		j.SetStatus("done")
		// 封面缓存 GC 放后台：MaybeCoverStoreGC 内部有 10 分钟节流和 in-flight
		// 互斥，并发调用安全；不阻塞任务条显示“完成”。下一次扫描启动后立刻
		// 中止本轮 GC，避免它拿着旧库引用快照删除新扫描正在复用的封面。
		go scan.MaybeCoverStoreGC(func() bool { return ScanJobBusy.Load() })
	})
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

func StartFix(req core.Obj, title string) *Job {
	// 修复槽位：CAS 抢占，抢不到直接返回 nil（调用方按 409 提示）。
	// 槽位归属在 NewJob 暴露指针之前写好，排队期间被取消也能正确释放。
	if !FixJobBusy.CompareAndSwap(false, true) {
		return nil
	}
	// 修复会原地改名/写标签，必须与扫描互斥：否则监听触发的增量扫描会扫到
	// 半写标签或改名中间态，在曲库里留下幽灵记录。抢不到就回滚修复槽。
	if !ScanJobBusy.CompareAndSwap(false, true) {
		FixJobBusy.Store(false)
		return nil
	}
	j := NewJob(core.OrDefault(title, "修复歌词"), "fix")
	j.HoldsFixSlot.Store(true)
	j.Request = core.CloneObj(req)
	ids := parseStringList(req["ids"])
	hadIDs := req["ids"] != nil
	actions := parseStringList(req["actions"])
	forceActions := parseStringList(req["force_actions"])
	lyricOpt := core.LyricOptionsFromReq(req)
	dryRun := true
	if b, ok := req["dry_run"].(bool); ok {
		dryRun = b
	}
	overwrite := false
	if b, _ := req["overwrite"].(bool); b {
		overwrite = true
	}
	force := false
	if b, _ := req["force"].(bool); b {
		force = true
	}
	return Default.Submit(j, func(j *Job) {
		// 槽位释放幂等：正常结束由 defer 释放；排队时被取消走 ReleaseQueuedSlots。
		// 两处都经 j.slotsReleased CAS 保证只放一次，不会清掉下一个修复抢到的槽位。
		var slotReleased atomic.Bool
		releaseSlot := func() {
			if slotReleased.CompareAndSwap(false, true) {
				j.ReleaseQueuedSlots()
			}
		}
		defer releaseSlot()
		targets := ids
		if len(targets) == 0 && !hadIDs && (len(actions) > 0 || len(forceActions) > 0) {
			// 指定动作但没给曲目 ID 时，旧逻辑会把它当成“全库执行”。
			// 重命名音频这类动作一旦全库跑，代价太大且难以撤销，直接拒绝。
			j.SetStageC("失败", "指定修复动作时必须同时提供曲目 ID", "fix_ids_required", nil)
			j.SetSummary(core.Obj{"error": "actions 缺少 ids"})
			j.SetStatus("error")
			return
		}
		if len(targets) == 0 && hadIDs {
			j.SetStageC("失败", "勾选的曲目已经不在曲库，已停止", "fix_selection_missing", nil)
			j.SetSummary(core.Obj{"error": "ids 没有对应曲目"})
			j.SetStatus("error")
			return
		}
		if len(targets) == 0 {
			for _, t := range TrackList() {
				targets = append(targets, core.Str(t["id"]))
			}
		}
		j.SetTotal(len(targets))
		applied := []interface{}{}
		skipped := []interface{}{}
		failed := []interface{}{}
		// 批量保存：逐首 saveTrackChecked 每次都会序列化并原子重写整个
		// tracks.json，几千首时写盘量是 O(N²)。这里先收集 fresh 记录，
		// 在循环末尾用一次 saveTracks 落盘；失败则整批计入 failed。
		pendingFresh := []core.Obj{}
		pendingBase := []core.Obj{}
		pendingApplied := []interface{}{}
		flushPending := func() {
			if len(pendingFresh) == 0 {
				return
			}
			if err := SaveTrackBatch(pendingFresh, pendingBase); err != nil {
				j.LogP("error", fmt.Sprintf("修复结果：%d 首曲库保存失败：%s", len(pendingFresh), err.Error()),
					"fix_save_failed", core.Obj{"n": len(pendingFresh), "detail": err.Error()})
				// 改名动作在写库之前就动了磁盘：不把文件搬回去，曲库会指向一个
				// 已不存在的旧路径，下次扫描按新路径重建记录，人工标记全丢。
				rolled, notRolled := 0, 0
				for i := range pendingBase {
					if i >= len(pendingFresh) {
						break
					}
					if ok := rollbackRenamed(pendingBase[i], pendingFresh[i]); ok {
						rolled++
					} else if core.Str(pendingBase[i]["path"]) != core.Str(pendingFresh[i]["path"]) {
						notRolled++
					}
				}
				if rolled > 0 {
					j.LogP("warn", fmt.Sprintf("曲库保存失败，已把 %d 首改名的文件搬回原位", rolled),
						"fix_rollback_ok", core.Obj{"n": rolled})
				}
				if notRolled > 0 {
					j.LogP("error", fmt.Sprintf("%d 首改名回滚失败，文件可能已不在曲库记录的旧路径上，请手动核对", notRolled),
						"fix_rollback_fail", core.Obj{"n": notRolled})
				}
				for _, item := range pendingApplied {
					row, _ := item.(core.Obj)
					reason := "曲库保存失败"
					reasonCode := "library_save_failed"
					if notRolled > 0 {
						reason += "，改名已尽量回滚（部分失败，见日志）"
						reasonCode = "library_save_failed_rollback"
					}
					failed = append(failed, core.Obj{"id": row["id"], "action": "save", "reason": reason, "reason_code": reasonCode})
				}
			} else {
				applied = append(applied, pendingApplied...)
			}
			pendingFresh = nil
			pendingBase = nil
			pendingApplied = nil
		}
		cancel := func() {
			flushPending()
			j.SetSummary(core.Obj{"applied": applied, "skipped": skipped, "failed": failed,
				"dry_run": dryRun, "cancelled": true})
			j.SetStatus("cancelled")
		}
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		cfg["bi"] = lyricOpt.Bi
		// 修复任务原地写已有文件（覆盖标签、更新 .lrc）：POSIX/Windows ACL
		// 都可能出现「目录不可建新文件但已有文件可写」的场景。
		// 去掉整根预检（blockedRootsForPaths 用 os.CreateTemp 测目录创建权限），
		// 让实际写入失败时由 media.WriteAudioTagsWithCover / store.AtomicWrite
		// 返回真实错误；下面是最后一道保险：即使标签库只返回裸的 permission denied
		// （不是 *os.PathError），也用曲目路径补上「哪个目录、怎么授权」。
		// 整批任务的根不可写保护在任务层已不存在——写盘失败自然停在那一首，其余继续。
		for i, id := range targets {
			if j.Cancelled() {
				cancel()
				return
			}
			rec := TrackByID(id)
			if rec == nil {
				skipped = append(skipped, core.Obj{"id": id, "reason": "曲目不在曲库里", "reason_code": "track_not_in_library"})
				j.Tick(i+1, id)
				continue
			}
			base := CopyObj(rec)
			j.Tick(i+1, core.Str(rec["name"]))
			done := map[string]string{}
			details := []string{}
			acts := []string{}
			// 这首曲目自身真实存在的问题动作。
			own := map[string]bool{}
			for _, is := range scan.IssueList(rec) {
				if f := core.Str(is["fix"]); f != "" {
					own[f] = true
				}
			}
			// 自建请求：只做请求里的、且这首曲目确实存在的问题动作。
			// 多选修复时前端传的是所选曲目的问题码并集，逐首照单全跑会把简繁转换、
			// 补抬头、修标签等动作套到没有该问题的曲目上，产生大量无意义失败。
			if len(actions) > 0 {
				for _, a := range actions {
					if _, ok := fix.ActionLabels[a]; !ok {
						continue
					}
					if !own[a] {
						skipped = append(skipped, core.Obj{"id": id, "action": a, "reason": "曲目没有该问题，未执行", "reason_code": "issue_absent"})
						continue
					}
					acts = append(acts, a)
				}
			} else {
				for _, is := range scan.IssueList(rec) {
					fix := core.Str(is["fix"])
					if fix == "download_lyric" || fix == "replace_lyric" || fix == "" {
						continue
					}
					if b, _ := is["manual"].(bool); b && !force {
						continue
					}
					if fix == "to_simplified" && lyricOpt.Zh != "t2s" {
						continue
					}
					if fix == "to_traditional" && lyricOpt.Zh != "s2t" {
						continue
					}
					if fix == "merge_bilingual" && lyricOpt.Bi == "std" {
						continue
					}
					if !contains(acts, fix) {
						acts = append(acts, fix)
					}
				}
			}
			for _, a := range forceActions {
				if !contains(acts, a) {
					acts = append(acts, a)
				}
			}
			// scan.IssueList 返回的是曲库内的共享 map；必须深拷贝后再写入 overwrite，
			// 否则预检也会污染内存曲库，且与其它 goroutine 构成无锁 map 读写。
			var issueForAction = func(a string) core.Obj {
				for _, is := range scan.IssueList(rec) {
					if core.Str(is["fix"]) == a {
						return is
					}
				}
				return core.Obj{}
			}
			for _, a := range acts {
				if done[a] != "" {
					continue
				}
				isReq := core.CloneObj(issueForAction(a))
				if overwrite {
					isReq["overwrite"] = true
				}
				msg, err := fix.RunActionWithOptions(rec, a, isReq, dryRun, lyricOpt)
				if errors.Is(err, fix.ErrNoChange) {
					// 动作检查后确认本来就是目标状态，没有写入任何东西。
					// 必须计入 skipped 而非 applied，否则「已处理 N 首」会虚报。
					j.LogP("info", fmt.Sprintf("%s · %s：无需修改，已跳过", core.Str(rec["name"]), fix.ActionLabels[a]),
						"fix_item_skip", core.Obj{"name": core.Str(rec["name"]), "action": fix.ActionLabels[a], "action_code": a})
					skipped = append(skipped, core.Obj{"id": id, "action": a, "reason": "无需修改", "reason_code": "no_change"})
					done[a] = "skip"
					continue
				}
				if err != nil {
					// 标签/歌词库可能只回裸的 "permission denied"，不带路径；
					// 用曲目路径补上下文（非权限错误会原样返回，不改变文案）。
					err = store.WrapDirWriteError(err, core.Str(rec["path"]))
					if dryRun {
						j.LogP("warn", fmt.Sprintf("%s · %s：%s", core.Str(rec["name"]), fix.ActionLabels[a], err.Error()),
							"fix_item_precheck_warn", core.Obj{"name": core.Str(rec["name"]), "action": fix.ActionLabels[a], "action_code": a, "detail": err.Error()})
						skipped = append(skipped, core.Obj{"id": id, "action": a, "reason": err.Error(), "reason_params": core.DetailParams(err)})
					} else {
						j.LogP("error", fmt.Sprintf("%s · %s：%s", core.Str(rec["name"]), fix.ActionLabels[a], err.Error()),
							"fix_item_error", core.Obj{"name": core.Str(rec["name"]), "action": fix.ActionLabels[a], "action_code": a, "detail": err.Error()})
						failed = append(failed, core.Obj{"id": id, "action": a, "reason": err.Error(), "reason_params": core.DetailParams(err)})
					}
					done[a] = "fail"
					continue
				}
				done[a] = "ok"
				details = append(details, msg)
			}
			if len(details) > 0 {
				j.LogP("info", core.Str(rec["name"])+"："+strings.Join(details, "；"),
					"fix_item_done", core.Obj{"name": core.Str(rec["name"]), "details": strings.Join(details, "；")})
				row := core.Obj{"id": id, "name": core.Str(rec["name"]), "details": strings.Join(details, "；")}
				if dryRun {
					applied = append(applied, row)
				} else {
					fresh := RecheckTrack(rec, core.Str(rec["lrc_path"]), cfg)
					fix.ApplyManual(fresh, fix.ManualOf(rec), nil)
					pendingFresh = append(pendingFresh, fresh)
					pendingBase = append(pendingBase, base)
					pendingApplied = append(pendingApplied, row)
				}
			}
		}
		flushPending()
		j.SetSummary(core.Obj{"applied": applied, "skipped": skipped, "failed": failed, "dry_run": dryRun})
		msg := fmt.Sprintf("已处理 %d 首", len(applied))
		if len(failed) > 0 {
			msg += fmt.Sprintf("，失败 %d", len(failed))
		}
		if len(skipped) > 0 {
			msg += fmt.Sprintf("，跳过 %d", len(skipped))
		}
		if dryRun {
			msg += "（仅预检，未写入）"
		}
		code := "fix_done"
		if dryRun {
			code = "fix_precheck_done"
		}
		j.SetStageC("完成", msg, code, core.Obj{
			"applied": len(applied), "failed": len(failed), "skipped": len(skipped), "dry_run": dryRun,
		})
		j.SetStatus("done")
	})
}

// ---------------- 下载任务 ----------------

func StartDownload(req core.Obj, title string) *Job {
	// 下载槽位：同一时刻只允许一个 download 任务，已有任务在跑时返回 nil，
	// 调用方据此提示「已有下载任务在进行」。其他类型任务不受影响。
	if !DownloadJobBusy.CompareAndSwap(false, true) {
		return nil
	}
	// 下载同样写盘（写 .lrc、写标签），与扫描互斥；抢不到回滚下载槽。
	if !ScanJobBusy.CompareAndSwap(false, true) {
		DownloadJobBusy.Store(false)
		return nil
	}
	j := NewJob(core.OrDefault(title, "匹配歌词"), "download")
	j.Request = core.CloneObj(req)
	albumIDs := parseStringList(req["album_ids"])
	ids := parseStringList(req["ids"])
	hadIDs := req["ids"] != nil
	dryRun := false
	if b, ok := req["dry_run"].(bool); ok {
		dryRun = b
	}
	// mode: missing（只补缺，默认）/ selected（缺的补，已有只覆盖 overwrite_ids）/
	// all（整张重下，仍默认保护 perfect/manual）。legacy overwrite=true 等价 all。
	mode := core.OrDefault(core.Str(req["mode"]), "missing")
	if b, _ := req["overwrite"].(bool); b {
		mode = "all"
	}
	if mode != "missing" && mode != "selected" && mode != "all" {
		mode = "missing"
	}
	overwriteIDs := parseStringList(req["overwrite_ids"])
	forceManual, _ := req["force_manual"].(bool)
	lyricOpt := core.LyricOptionsFromReq(req)
	return Default.Submit(j, func(j *Job) {
		// 与扫描槽位同理：排队任务被取消时 RequestCancel 会释放一次，
		// 这里用幂等释放，避免重复清理把后来任务刚抢到的槽位清掉。
		var slotReleased atomic.Bool
		releaseSlot := func() {
			if slotReleased.CompareAndSwap(false, true) {
				j.ReleaseQueuedSlots()
			}
		}
		defer releaseSlot()
		targets := ids
		scopeByAlbum := len(albumIDs) > 0
		if scopeByAlbum {
			targets = append([]string{}, idsInAlbums(albumIDs)...)
			if len(targets) == 0 {
				// 显式给了专辑却找不到曲目，必须报错；绝不能回退成全库缺歌词。
				j.SetStageC("失败", "选中的专辑没有曲目，已停止，不会回退全库", "selection_album_empty", nil)
				j.SetSummary(core.Obj{"error": "album_ids 没有对应曲目", "album_ids": albumIDs})
				j.SetStatus("error")
				return
			}
		}
		if len(targets) == 0 && hadIDs {
			j.SetStageC("失败", "勾选的曲目已经不在曲库，已停止，不会回退全库", "selection_tracks_missing", nil)
			j.SetSummary(core.Obj{"error": "ids 没有对应曲目"})
			j.SetStatus("error")
			return
		}
		if len(targets) == 0 {
			// 只有完全没给范围（既没有 album_ids 也没有 ids）时才允许全库缺歌词。
			for _, t := range TrackList() {
				if core.Str(t["lrc_path"]) == "" {
					targets = append(targets, core.Str(t["id"]))
				}
			}
		}
		j.SetTotal(len(targets))
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		cfg["bi"] = lyricOpt.Bi
		var downloaded, skipped, failed []interface{}
		// 下载循环同样把逐首写库改成末尾一次批量写；取消时先落盘再退出，
		// 避免已经写入的歌词文件在曲库里没有登记。
		pendingFresh := []core.Obj{}
		pendingBase := []core.Obj{}
		pendingDownloaded := []interface{}{}
		flushPending := func() {
			if len(pendingFresh) == 0 {
				return
			}
			if err := SaveTrackBatch(pendingFresh, pendingBase); err != nil {
				j.LogP("error", fmt.Sprintf("下载结果：%d 首曲库保存失败：%s", len(pendingFresh), err.Error()),
					"lyrics_save_failed", core.Obj{"n": len(pendingFresh), "detail": err.Error()})
				for _, item := range pendingDownloaded {
					row, _ := item.(core.Obj)
					failed = append(failed, core.Obj{"id": row["id"], "reason": "歌词已写入，但曲库保存失败", "reason_code": "lyrics_saved_index_failed"})
				}
			} else {
				downloaded = append(downloaded, pendingDownloaded...)
			}
			pendingFresh = nil
			pendingBase = nil
			pendingDownloaded = nil
		}
		cancel := func() {
			flushPending()
			j.SetSummary(core.Obj{"downloaded": downloaded, "skipped": skipped, "failed": failed,
				"dry_run": dryRun, "mode": mode, "cancelled": true})
			j.SetStatus("cancelled")
		}
		for i, id := range targets {
			if j.Cancelled() {
				cancel()
				return
			}
			rec := TrackByID(id)
			if rec == nil {
				skipped = append(skipped, core.Obj{"id": id, "reason": "曲目不在曲库里", "reason_code": "track_not_in_library"})
				j.Tick(i+1, id)
				continue
			}
			base := CopyObj(rec)
			j.Tick(i+1, core.Str(rec["name"]))
			if b, _ := rec["instrumental"].(bool); b {
				skipped = append(skipped, core.Obj{"id": id, "reason": "纯音乐", "reason_code": "instrumental_skip"})
				continue
			}
			// 已有歌词默认一律保留：删除 app 数据重扫后，旧曲目记录会丢，
			// 但 .lrc 还在；即使平台专辑已映射到具体 song_id，也不能因此
			// 把用户已经修过的歌词再整批覆盖。
			if core.Str(rec["lrc_path"]) != "" {
				if mode == "missing" {
					skipped = append(skipped, core.Obj{"id": id, "reason": "已有歌词", "reason_code": "lyrics_exists"})
					continue
				}
				if mode == "selected" && !contains(overwriteIDs, id) {
					skipped = append(skipped, core.Obj{"id": id, "reason": "已有歌词，未勾选覆盖", "reason_code": "lyrics_exists_no_overwrite"})
					continue
				}
				if fix.LyricLocked(rec) && !forceManual {
					skipped = append(skipped, core.Obj{"id": id, "reason": "已人工确认或标记，默认保留", "reason_code": "lyrics_manual_keep"})
					continue
				}
			}
			pr := match.ChooseForTrack(rec, cfg, j.Logf)
			if pr != nil && pr.Err != nil {
				failed = append(failed, core.Obj{"id": id, "reason": "平台取词失败（网络/风控），可重试：" + pr.Err.Error(),
					"reason_code": "platform_lyrics_failed", "reason_params": core.DetailParams(pr.Err)})
				j.LogP("warn", core.Str(rec["name"])+"：平台取词失败，可重试："+pr.Err.Error(),
					"lyrics_platform_failed", core.Obj{"name": core.Str(rec["name"]), "detail": pr.Err.Error()})
				continue
			}
			if pr == nil || pr.Text == "" {
				skipped = append(skipped, core.Obj{"id": id, "reason": "没有匹配够好的候选", "reason_code": "no_good_candidate"})
				j.LogP("info", core.Str(rec["name"])+"：没有匹配够好的候选",
					"lyrics_no_candidate", core.Obj{"name": core.Str(rec["name"])})
				continue
			}
			path, lines, err := fix.SaveLyricWithOptions(rec, pr.Text, dryRun, lyricOpt)
			if err != nil {
				failed = append(failed, core.Obj{"id": id, "reason": err.Error(), "reason_params": core.DetailParams(err)})
				j.LogP("error", core.Str(rec["name"])+"："+err.Error(),
					"lyrics_write_failed", core.Obj{"name": core.Str(rec["name"]), "detail": err.Error()})
				continue
			}
			// 摘要里只放 id/名字/来源/行数/评分：歌词正文动辄几十 KB，
			// 塞进 summary 会被 /api/jobs 每秒轮询放大到几十~几百 MB，
			// 并且随曲目数线性占内存（快照还保留最近 60 个完成的任务）。
			row := core.Obj{"id": id, "name": core.Str(rec["name"]), "source": pr.Cand.Source,
				"score": pr.Score, "lines": lines, "path": path}
			if !dryRun {
				rec["lrc_path"] = path
				rec["lrc_name"] = filepath.Base(path)
				fresh := RecheckTrack(rec, path, cfg)
				ApplyLyricReview(fresh, pr)
				pendingFresh = append(pendingFresh, fresh)
				pendingBase = append(pendingBase, base)
				pendingDownloaded = append(pendingDownloaded, row)
			} else {
				downloaded = append(downloaded, row)
			}
			j.LogP("info", fmt.Sprintf("%s：%s 写入 %d 行（评分 %.0f，%s）", core.Str(rec["name"]), pr.Cand.Source, lines, pr.Score, pr.How),
				"lyrics_written", core.Obj{"name": core.Str(rec["name"]), "source": pr.Cand.Source, "lines": lines, "score": pr.Score, "how": pr.How})
		}
		flushPending()
		j.SetSummary(core.Obj{"downloaded": downloaded, "skipped": skipped, "failed": failed, "dry_run": dryRun, "mode": mode})
		j.SetStageC("完成", fmt.Sprintf("写入 %d 首，跳过 %d，失败 %d", len(downloaded), len(skipped), len(failed)), "lyrics_download_done", core.Obj{"n": len(downloaded), "skipped": len(skipped), "failed": len(failed)})
		j.SetStatus("done")
	})
}

// ---------------- 联网核对 ----------------

// StartResolve 把「自动匹配专辑」从同步接口改为后台任务。
// 原先 /api/albums/resolve 在单次 HTTP 请求里串行访问外部平台，专辑多时
// 必然超过飞牛网关/反代的超时（504），前端拿到的不是 JSON 而是网关错误页。
// 这里改为秒回任务 ID，长耗时操作放后台队列，前端轮询进度。
// resolveLiveItem 把匹配结果压成前端卡片需要的字段。完整 meta 里还有
// songs/songs_meta/alternatives 等大字段，不能塞进每秒轮询的任务快照。
func resolveLiveItem(albumID string, meta core.Obj) core.Obj {
	songs := 0
	switch v := meta["songs"].(type) {
	case []interface{}:
		songs = len(v)
	case []core.Obj:
		songs = len(v)
	}
	state := core.Str(meta["state"])
	if state == "" {
		state = "auto"
	}
	return core.Obj{
		"album_id":      albumID,
		"name":          core.Str(meta["name"]),
		"state":         state,
		"source":        core.Str(meta["source"]),
		"platform_id":   core.Str(meta["id"]),
		"year":          core.NumOr(meta["year"], 0),
		"tracks_total":  core.NumOr(meta["tracks_total"], 0),
		"songs_total":   songs,
		"manual":        meta["manual"] == true,
		"ambiguous":     meta["ambiguous"] == true,
		"version_count": core.NumOr(meta["version_count"], 0),
		"version_diff":  core.NumOr(meta["version_diff"], 0),
	}
}

func StartResolve(req core.Obj, title string) *Job {
	j := NewJob(core.OrDefault(title, "自动匹配专辑"), "resolve")
	j.Request = core.CloneObj(req)
	ids := parseStringList(req["album_ids"])
	force, _ := req["force"].(bool)
	return Default.Submit(j, func(j *Job) {
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		// SetTotal 必须放在 resolveAlbumsEx 之前，否则整个运行期间前端看到的 total=0，
		// jobPct(j) = progress/0 永远是 0%，进度条不显示百分比。
		j.SetTotal(len(ids))
		j.TickC(0, "准备匹配平台专辑…", "lyrics_album_match_start", nil)
		matched, failed, failedItems := albummeta.ResolveAlbumsEx(cfg, ids, force,
			func(done, total int) {
				j.TickC(done, fmt.Sprintf("正在匹配平台专辑（%d/%d）", done, total),
					"lyrics_album_match_progress", core.Obj{"done": done, "total": total})
			},
			func() bool { return j.Cancelled() },
			func(albumID string, meta core.Obj) {
				j.AddLiveItem(resolveLiveItem(albumID, meta))
			})
		j.Tick(len(ids), "")
		if j.Cancelled() {
			j.SetSummary(core.Obj{"matched": len(matched), "failed": len(failed), "cancelled": true})
			j.LogC("info", "任务已取消，已匹配的专辑已保存", "resolve_cancelled")
			j.SetStatus("cancelled")
			return
		}
		j.LogP("info", fmt.Sprintf("专辑匹配：成功 %d 张，未匹配 %d 张", len(matched), len(failed)),
			"resolve_result", core.Obj{"ok": len(matched), "bad": len(failed)})
		j.SetSummary(core.Obj{"matched": len(matched), "failed": len(failed),
			"items": matched, "failed_detail": failed, "failed_detail_items": failedItems})
		j.SetStatus("done")
	})
}

// StartCandidates 把「单曲多源检索候选」从同步接口改为后台任务。
// 原先 /api/candidates 在一次请求里串行检索三个平台、再逐条拉歌词正文，
// 候选多时会被飞牛网关超时掐断（504）。任务化后接口秒回，网络请求绑定
// 任务 ctx，可取消、不占网关连接。
func StartCandidates(req core.Obj, title string) *Job {
	j := NewJob(core.OrDefault(title, "检索歌词候选"), "candidates")
	return Default.Submit(j, func(j *Job) {
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		res, err := albummeta.CandidatesPayload(cfg, req)
		if err != nil {
			params := core.DetailParams(err)
			j.SetStageC("失败", err.Error(), "candidates_error", params)
			j.SetSummary(core.Obj{"error": err.Error(), "error_code": "candidates_error", "error_params": params})
			j.LogP("error", err.Error(), "candidates_error", params)
			j.SetStatus("error")
			return
		}
		n := 0
		if arr, ok := res["candidates"].([]interface{}); ok {
			n = len(arr)
		}
		j.SetTotal(n)
		j.Tick(n, "")
		j.SetSummary(res)
		j.SetStatus("done")
	})
}

// StartArtistAliases 把「联网查询歌手别名」任务化：该查询对最多 300 位歌手
// 逐个访问网易云搜索、总预算 120 秒，在 HTTP 请求里同步跑必然被飞牛网关
// 判 504。改为后台任务后接口秒回，结果放 summary，取消可中断在途请求。
func StartArtistAliases() *Job {
	j := NewJob("联网查询歌手别名", "artist_aliases")
	return Default.Submit(j, func(j *Job) {
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		j.SetStage("查询", "正在逐个查询网易云歌手别名…")
		res := match.SuggestOnlineArtistAliasesWithCfg(cfg, j.Context())
		if j.Cancelled() {
			j.SetStatus("cancelled")
			return
		}
		j.SetTotal(int(core.NumOr(res["requested"], 0)))
		j.Tick(int(core.NumOr(res["checked"], 0)), "")
		j.SetSummary(res)
		j.SetStatus("done")
	})
}

// StartAlbumVersions 把「专辑版本查询」任务化：albumVersionsPy 串行搜索多个
// 平台并拉专辑详情，平台慢时同样会触发网关 504。
func StartAlbumVersions(req core.Obj, title string) *Job {
	j := NewJob(core.OrDefault(title, "查询专辑版本"), "album_versions")
	return Default.Submit(j, func(j *Job) {
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		res := albummeta.AlbumVersionsForAPI(cfg, core.Str(req["album_id"]), core.Str(req["album_name"]),
			core.Str(req["artist"]), core.Str(req["platforms"]))
		j.SetSummary(res)
		j.SetStatus("done")
	})
}

// StartAlbumPreview 把「整张专辑下载预览」任务化：逐首检索平台歌词并生成
// 差异，曲目多时同步请求会超时。
func StartAlbumPreview(req core.Obj, title string) *Job {
	j := NewJob(core.OrDefault(title, "生成整张专辑预览"), "album_preview")
	albumID := core.Str(req["album_id"])
	forceAll, _ := req["force_all"].(bool)
	return Default.Submit(j, func(j *Job) {
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		res, err := PreviewAlbumDownloadWithCfg(cfg, albumID, forceAll)
		if err != nil {
			params := core.DetailParams(err)
			j.SetStageC("失败", err.Error(), "album_preview_error", params)
			j.SetSummary(core.Obj{"error": err.Error(), "error_code": "album_preview_error", "error_params": params})
			j.LogP("error", err.Error(), "album_preview_error", params)
			j.SetStatus("error")
			return
		}
		if n, ok := core.NumOr(res["tracks"], 0), true; ok {
			j.SetTotal(int(n))
			j.Tick(int(n), "")
		}
		j.SetSummary(res)
		j.SetStatus("done")
	})
}

func StartVerify(req core.Obj, title string) *Job {
	j := NewJob(core.OrDefault(title, "核对歌词内容"), "verify")
	albumIDs := parseStringList(req["album_ids"])
	ids := parseStringList(req["ids"])
	hadIDs := req["ids"] != nil
	return Default.Submit(j, func(j *Job) {
		targets := ids
		scopeByAlbum := len(albumIDs) > 0
		if scopeByAlbum {
			targets = append([]string{}, idsInAlbums(albumIDs)...)
			if len(targets) == 0 {
				// 与下载一致：显式给了专辑却找不到曲目，直接报错，不回退全库。
				j.SetStageC("失败", "选中的专辑没有曲目，已停止，不会回退全库", "selection_album_empty", nil)
				j.SetSummary(core.Obj{"error": "album_ids 没有对应曲目", "album_ids": albumIDs})
				j.SetStatus("error")
				return
			}
		}
		if len(targets) == 0 && hadIDs {
			j.SetStageC("失败", "勾选的曲目已经不在曲库，已停止，不会回退全库", "selection_tracks_missing", nil)
			j.SetSummary(core.Obj{"error": "ids 没有对应曲目"})
			j.SetStatus("error")
			return
		}
		if len(targets) == 0 && !scopeByAlbum {
			for _, t := range TrackList() {
				if core.Str(t["lrc_path"]) != "" {
					targets = append(targets, core.Str(t["id"]))
				}
			}
		}
		j.SetTotal(len(targets))
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		full := false
		if b, ok := req["full"].(bool); ok {
			full = b
		}
		good, warn, wrong, unknown := 0, 0, 0, 0
		reused := 0
		skippedOld := 0
		skippedNoLRC := 0
		saveFailed := 0
		// 核对结论也只批量落盘一次；取消时先保存已经核对完的曲目。
		pending := []core.Obj{}
		pendingBase := []core.Obj{}
		flushPending := func() {
			if len(pending) == 0 {
				return
			}
			if err := SaveTrackBatch(pending, pendingBase); err != nil {
				saveFailed += len(pending)
				j.LogP("error", fmt.Sprintf("核对结果：%d 首曲库保存失败：%s", len(pending), err.Error()),
					"verify_save_failed", core.Obj{"n": len(pending), "detail": err.Error()})
			}
			pending = nil
			pendingBase = nil
		}
		cancel := func() {
			flushPending()
			j.SetSummary(core.Obj{"ok": good, "warn": warn, "wrong": wrong, "unknown": unknown,
				"this_run": good + warn + wrong + unknown, "count": wrong, "skipped": skippedOld,
				"reused":        reused,
				"skipped_count": skippedOld, "skipped_no_lrc": skippedNoLRC, "save_failed": saveFailed,
				"cancelled": true})
			j.SetStatus("cancelled")
		}
		for i, id := range targets {
			if j.Cancelled() {
				cancel()
				return
			}
			rec := TrackByID(id)
			if rec == nil {
				j.Tick(i+1, id)
				continue
			}
			// 核对只处理有 .lrc 的曲目；没有歌词直接跳过，不产生 unknown 洪水。
			if core.Str(rec["lrc_path"]) == "" {
				skippedNoLRC++
				j.Tick(i+1, core.Str(rec["name"]))
				continue
			}
			// 纯音乐不参与联网核对（与 1.8.38 一致）
			if b, ok := rec["instrumental"].(bool); ok && b {
				j.Tick(i+1, core.Str(rec["name"]))
				skippedOld++
				continue
			}
			// 增量：歌词没改、规则版本相同、上次已有结论 → 直接跳过
			if v, ok := rec["verify"].(core.Obj); ok && !full {
				st := core.Str(v["status"])
				if scan.SameSig(v["sig"], fix.FileSig(core.Str(rec["lrc_path"]))) && core.Str(v["rules"]) == scan.RulesVer &&
					(st == "ok" || st == "warn" || st == "wrong" || st == "unknown") {
					// 复用上轮结论：算「跳过」，不能累加 ok/warn/wrong，
					// 否则 this_run 会把没发起网络核对的曲目也算进去。
					reused++
					j.Tick(i+1, core.Str(rec["name"]))
					skippedOld++
					continue
				}
			}
			j.Tick(i+1, core.Str(rec["name"]))
			// base 必须在 CheckTrack 之前取：识别出的 instrumental 是在 rec 上
			// 原地改的，先 CopyObj 会把这条结论丢掉，三方合并时又按「任务没改
			// 这个字段」回退库里的旧值。
			base := CopyObj(rec)
			res := CheckTrack(rec, cfg, 5, 2, 0.3, 0.55)
			if b, ok := res["instrumental"].(bool); ok && b {
				rec["instrumental"] = true
				if core.Str(rec["instrumental_by"]) == "" {
					rec["instrumental_by"] = "平台占位歌词"
				}
			}
			status := core.Str(res["status"])
			switch status {
			case "wrong":
				wrong++
			case "warn":
				warn++
			case "ok":
				good++
			default:
				unknown++
			}
			detail := core.Str(res["detail"])
			scan.DropIssue(rec, "lrc_wrong")
			if status == "wrong" {
				scan.AddIssue(rec, "lrc_wrong", "high", detail, "replace_lyric",
					core.Obj{"reason": "content", "sim": mathRound(core.NumOr(res["sim"], 0), 3),
						"source": core.Str(res["source"])})
			} else if status == "warn" {
				scan.AddIssue(rec, "lrc_wrong", "medium", detail, "replace_lyric",
					core.Obj{"reason": "content", "sim": mathRound(core.NumOr(res["sim"], 0), 3),
						"source": core.Str(res["source"])})
			} else {
				scan.RecomputeStatus(rec)
			}
			rec["verify"] = core.Obj{"status": status, "sim": mathRound(core.NumOr(res["sim"], 0), 3),
				"source": core.Str(res["source"]), "detail": detail, "at": time.Now().Unix(),
				"rules": scan.RulesVer, "sig": fix.FileSig(core.Str(rec["lrc_path"]))}
			pending = append(pending, rec)
			pendingBase = append(pendingBase, base)
			if i%5 == 0 && detail != "" {
				j.LogP("info", core.Str(rec["name"])+"："+detail,
					"verify_item", core.Obj{"name": core.Str(rec["name"]), "detail": detail})
			}
		}
		flushPending()
		j.SetSummary(core.Obj{"ok": good, "warn": warn, "wrong": wrong, "unknown": unknown,
			"this_run": good + warn + wrong + unknown, "count": wrong, "skipped": skippedOld,
			"reused":        reused,
			"skipped_count": skippedOld, "skipped_no_lrc": skippedNoLRC, "save_failed": saveFailed})
		j.SetStageC("完成", fmt.Sprintf("相似 %d，偏低 %d，疑似错配 %d，未核对 %d，无歌词跳过 %d",
			good, warn, wrong, unknown, skippedNoLRC), "lyrics_verify_done", core.Obj{"good": good, "warn": warn, "wrong": wrong, "unknown": unknown, "skipped": skippedNoLRC})
		j.SetStatus("done")
	})
}

func mathRound(v float64, n int) float64 { return core.MathRound(v, n) }

func LyricSimilarity(a, b string) float64 {
	la := LyricCompareLines(a)
	lb := LyricCompareLines(b)
	if len(la) == 0 {
		return 0
	}
	lb = MatchScript(la, lb)
	set := map[string]bool{}
	for _, e := range lb {
		set[e] = true
	}
	same := 0
	for _, e := range la {
		if set[e] {
			same++
		}
	}
	return mathMin(1, float64(same)/float64(len(la)))
}

// LyricCompareLines 取可比对歌词行。
// 有 [mm:ss] 时间轴就按时间轴条目取正文；没有时间轴的纯文本歌词按行取。
// 本地是纯文本时，原来的 parseText 会返回 0 条，导致相似度恒为 0。
func LyricCompareLines(text string) []string {
	text = core.NormalizeText(text)
	var out []string
	if p := core.ParseText(text); len(p.Entries) > 0 {
		for _, e := range p.Entries {
			if l := NormCompareLine(e.Text); l != "" {
				out = append(out, l)
			}
		}
		return out
	}
	for _, ln := range strings.Split(text, "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "[") || core.MetaTagRe.MatchString(ln) {
			continue
		}
		if l := NormCompareLine(ln); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// NormCompareLine 去掉括号里的和声/注释，再走 normLine。
// 例如 "It's been so long (long)" 与 "It's been so long" 视为同一行。
func NormCompareLine(text string) string {
	var b strings.Builder
	depth := 0
	for _, r := range text {
		switch r {
		case '(', '（':
			depth++
			continue
		case ')', '）':
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth == 0 {
			b.WriteRune(r)
		}
	}
	return core.NormLine(b.String())
}

// MatchScript 只保留与本地歌词同一书写系统的候选行。
// 平台给中英双语时，本地是英文就丢掉中文翻译行，避免行数差和相似度被翻译行带偏。
func MatchScript(local, cand []string) []string {
	localCJKLine, localLatinLine := false, false
	for _, s := range local {
		cjk, latin := scriptCount(s)
		localCJKLine = localCJKLine || cjk > 0
		localLatinLine = localLatinLine || latin > 0
	}
	// 本地本身是中英双语时，两种文字都属于正文；过滤其中一种会让
	// 完全相同的双语歌词也只有约一半相似度。
	if localCJKLine && localLatinLine {
		return cand
	}
	var lc, ll int
	for _, s := range local {
		cjk, latin := scriptCount(s)
		lc += cjk
		ll += latin
	}
	if lc == 0 && ll == 0 {
		return cand
	}
	out := make([]string, 0, len(cand))
	if ll > lc {
		for _, s := range cand {
			if cjk, _ := scriptCount(s); cjk == 0 {
				out = append(out, s)
			}
		}
	} else if lc > ll {
		for _, s := range cand {
			if cjk, _ := scriptCount(s); cjk > 0 {
				out = append(out, s)
			}
		}
	} else {
		return cand
	}
	return out
}

func scriptCount(s string) (cjk, latin int) {
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
			latin++
		case r >= 0x3400 && r <= 0x4DBF, r >= 0x4E00 && r <= 0x9FFF:
			cjk++
		}
	}
	return
}

func LyricLineCount(text string) int {
	return len(LyricCompareLines(text))
}

func mathMin(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

// ---------------- 全自动 ----------------

func StartAuto(req core.Obj, title string) *Job {
	if !AutoJobBusy.CompareAndSwap(false, true) {
		return nil
	}
	// 全自动和扫描共用重任务槽位。全自动可能重新扫描、批量写歌词/标签，
	// 不能与扫描或另一个全自动并行。
	if !ScanJobBusy.CompareAndSwap(false, true) {
		AutoJobBusy.Store(false)
		return nil
	}
	// 前端启动任务时标题已按当前语言翻译过；后端自动触发的任务只能给中文
	// 兜底，动态标题用 title_code/title_params 让英文界面也能翻。
	titleParams, _ := req["title_params"].(core.Obj)
	j := NewJobC(core.OrDefault(title, "全自动整理"), "auto", core.Str(req["title_code"]), titleParams)
	// 全自动按 0-100 的百分比上报；不设置 total 会让前端一直按 0% 渲染。
	j.SetTotal(100)
	j.HoldsAutoSlot.Store(true)
	j.HoldsScanSlot.Store(true)
	return Default.Submit(j, func(j *Job) {
		// 与扫描槽位同理：正常完成/取消会提前释放槽位让自动刮削接上，
		// defer 不能再次无条件 Store(false)，否则会清掉后来任务持有的槽位。
		var slotsReleased atomic.Bool
		releaseSlots := func() {
			if slotsReleased.CompareAndSwap(false, true) {
				j.ReleaseQueuedSlots()
			}
		}
		defer releaseSlots()
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		full := boolReq(req, "full", false)
		albumIDs := parseStringList(req["album_ids"])
		trackIDs := parseStringList(req["ids"])
		scoped := len(albumIDs) > 0 || len(trackIDs) > 0
		dryRun := boolReq(req, "dry_run", false)
		doDownload := boolReq(req, "download", true)
		doLocalFix := boolReq(req, "local_fix", true)
		doTagFix := boolReq(req, "tag_fix", store.CfgBool(store.LoadConfig(), "tag_write")) // 默认尊重全局 tag_write 设置；前端显式传 tag_fix 可覆盖
		doAlbumMatch := boolReq(req, "album_match", true)
		doInstrumental := boolReq(req, "instrumental", true)
		// 自动整理落位的曲目：路径由整理决定，自动流程只补歌词，不写标签、不改名。
		ownedPaths, ownedErr := organizeOwnedPaths()
		if ownedErr != nil {
			// 账本读不出时无法判断哪些路径由整理决定：自动改名一律跳过。
			// 以前这里返回空集合，护栏静默失效，整理好的目录会被按标签重排冲掉。
			Logf("WARN", "Intake ledger unavailable; skipping all automatic renames: "+ownedErr.Error())
		}
		lyricOpt := core.LyricOptionsFromReq(req)
		cfg["bi"] = lyricOpt.Bi
		if _, ok := req["fill_meta"].(bool); !ok {
			lyricOpt.FillMeta = true
		}
		inScope := func(t core.Obj) bool {
			if len(albumIDs) > 0 && contains(albumIDs, core.Str(t["album_id"])) {
				return true
			}
			if len(trackIDs) > 0 && contains(trackIDs, core.Str(t["id"])) {
				return true
			}
			return len(albumIDs) == 0 && len(trackIDs) == 0
		}

		var source []core.Obj
		var snap core.Obj
		var scanStarted int64
		// 非预检模式在扫描/占位写入之后重新读取当前曲库，避免继续用进入任务时的
		// 旧快照做下载/修复判断：用户在本任务运行期间打的纯音乐、人工处理或
		// 新写入的歌词，必须立刻影响后续阶段，不能被旧快照覆盖。
		refreshSource := func() {
			if dryRun {
				return
			}
			fresh := TrackList()
			if scoped {
				keep := make([]core.Obj, 0, len(fresh))
				for _, t := range fresh {
					if inScope(t) {
						keep = append(keep, t)
					}
				}
				source = keep
				return
			}
			source = fresh
		}
		instrumentalDone, saveFailed := 0, 0
		got, axisGot, plannedDownload := 0, 0, 0
		downloadFailed := 0
		fixed, formatted := 0, 0
		tagged, covers := 0, 0
		albumResolved, albumFailed := 0, 0
		// 取消时也要保留已经完成的数量，前端不能只看到一个空洞的“已取消”。
		setAutoCancelled := func() {
			scopeTracks := 0
			for _, t := range source {
				if inScope(t) {
					scopeTracks++
				}
			}
			j.SetSummary(core.Obj{
				"tracks": scopeTracks, "downloaded": got, "axis_downloaded": axisGot,
				"planned_download": plannedDownload, "fixed": fixed, "formatted": formatted,
				"instrumental": instrumentalDone, "album_resolved": albumResolved,
				"album_failed": albumFailed, "tagged": tagged, "covers": covers,
				"download_failed": downloadFailed,
				"save_failed":     saveFailed, "dry_run": dryRun, "cancelled": true,
			})
			releaseSlots()
			j.SetStatus("cancelled")
		}
		if scoped {
			// 选中范围不重扫全库：读取现有入库记录，后续阶段全部只作用于这个范围。
			j.SetStage("读取", "正在读取选中曲目…")
			for _, t := range TrackList() {
				if inScope(t) {
					source = append(source, t)
				}
			}
			if j.Cancelled() {
				setAutoCancelled()
				return
			}
			if len(source) == 0 {
				j.SetStageC("失败", "选中的曲目没有入库记录，已停止，不会回退全库", "auto_selection_missing", nil)
				j.SetSummary(core.Obj{"error": "album_ids/ids 没有对应曲目", "album_ids": albumIDs, "ids": trackIDs})
				j.SetStatus("error")
				return
			}
			snap = core.Obj{}
		} else {
			j.SetStage("扫描", "正在扫描曲库…")
			scanStarted = time.Now().Unix()
			scanCfg := core.CloneObj(cfg)
			scanCfg["bi"] = lyricOpt.Bi
			if dryRun {
				scanCfg["write_instrumental_lrc"] = false
			}
			res := scan.ScanLibraryDeferred(scanCfg, dbSnapshot(), full, func(i, total int, p scan.Progress) {
				if total > 0 {
					tickScanProgress(j, i*30/total, p)
				}
			}, j.Cancelled)
			defer res.ReleaseEmbeddedCovers()
			// 取消或目录不可访问时结果残缺，绝不能写库，否则会用半份/空结果
			// 覆盖整库，丢掉未扫描曲目与人工标记。
			if j.Cancelled() || res.Stopped {
				j.LogC("warn", "扫描已取消，曲库未改动，自动整理停止", "auto_organize_scan_cancelled")
				setAutoCancelled()
				return
			}
			if len(res.BadRoots) > 0 {
				j.LogP("error", "以下音乐目录不可访问，自动整理已停止，曲库未改动："+strings.Join(res.BadRoots, "；"),
					"auto_org_bad_roots", core.Obj{"roots": strings.Join(res.BadRoots, "; ")})
				j.SetSummary(core.Obj{"error": "音乐目录不可访问，曲库未改动", "bad_roots": res.BadRoots})
				j.SetStatus("error")
				return
			}
			source = res.Tracks
			db := core.Obj{"tracks": core.Obj{}, "stats": res.Stats, "orphans": res.Orphans, "updated": time.Now().Unix()}
			tmap := core.Obj{}
			for _, t := range res.Tracks {
				tmap[core.Str(t["id"])] = t
			}
			prevTracks := store.DbTracks(dbSnapshot())
			// 与 StartScan 一致：空扫描保护必须在任何保留逻辑之前，并用本次
			// 真实扫描数判断；否则旧记录回填 tmap 后保护被掩盖，自动整理还会
			// 拿空 source 继续往下走。
			emptyRoots := SuspiciousEmptyRootsWithAliases(scanCfg, CanonicalTopRoots(scanCfg, store.MusicDirs(scanCfg)), prevTracks, res.Tracks, res.BadRoots)
			if EmptyScanBlocked(len(res.Tracks), len(prevTracks)) {
				SaveScanDiag(j.ID, j.Title, res.SkippedDirs, emptyRoots, res.BadRoots)
				j.LogP("warn", fmt.Sprintf("没有发现音频文件（曲库原有 %d 首），自动整理已停止，曲库保持不变。请确认音乐目录路径是否正确、目录里是否真的有音乐文件。", len(prevTracks)),
					"auto_org_no_audio_prev", core.Obj{"prev": len(prevTracks)})
				j.SetSummary(core.Obj{
					"warning": "未发现音频文件：曲库未改动", "found": 0, "previous": len(prevTracks),
					"empty_roots": emptyRoots,
					// 与手动扫描一致：跳过目录清单要有数量与可下载入口。
					"skipped_count": len(res.SkippedDirs), "skipped_dirs": capSkippedDirs(res.SkippedDirs),
					"skipped_dirs_total": len(res.SkippedDirs),
				})
				j.SetStage("完成", "未发现音频文件 · 曲库未改动")
				// 先释放槽位再置 done（与 StartScan 一致）：前端看到 done 立刻
				// 点扫描时不能再被 409 卡一下。releaseSlots 幂等，defer 里再调无副作用。
				releaseSlots()
				j.SetStatus("done")
				return
			}
			// 全自动与手动扫描使用同一条数据保护线：跳过目录和可疑空根下
			// 的旧记录都不能因为本次结果缺失而被整库替换删掉。
			if len(res.SkippedDirs) > 0 {
				skippedProtect := append(append([]string{}, res.SkippedDirs...), scan.AliasRoots(scanCfg, res.SkippedDirs)...)
				kept := PreserveSkippedRecords(prevTracks, tmap, skippedProtect)
				j.LogP("warn", fmt.Sprintf("有 %d directories读取失败，这些目录下的 %d 首旧记录已保留",
					len(res.SkippedDirs), kept),
					"auto_org_dirs_skipped", core.Obj{"count": len(res.SkippedDirs), "kept": kept})
			}
			if len(emptyRoots) > 0 {
				kept := PreserveSkippedRecords(prevTracks, tmap, scan.AliasRoots(scanCfg, emptyRoots))
				j.LogP("warn", fmt.Sprintf("有 %d 个音乐根上次有曲目、本次扫到 0 首，已保留这些根下的 %d 首旧记录：%s",
					len(emptyRoots), kept, strings.Join(emptyRoots, "；")),
					"auto_org_empty_roots", core.Obj{"count": len(emptyRoots), "kept": kept, "roots": strings.Join(emptyRoots, "; ")})
			}
			// 与 StartScan 一致：自动刮削基线跨扫描保留，否则每次全自动整理
			// 都会把整库当成「新增」重新处理，重试计数也被清零。
			for id, tv := range tmap {
				t, _ := tv.(core.Obj)
				old, _ := prevTracks[id].(core.Obj)
				if t == nil || old == nil {
					continue
				}
				for _, k := range []string{"auto_sig", "auto_at", "auto_try", "auto_try_sig"} {
					if v, ok := old[k]; ok {
						t[k] = v
					}
				}
			}
			// 空扫描保护（同 StartScan）已在上方保留逻辑之前判断，这里不再重复。
			db["tracks"] = tmap
			snapAlbums := dbSnapshot()
			m, _ := snapAlbums["albums"].(core.Obj)
			if len(m) == 0 {
				if legacy, ok := snapAlbums["album_meta"].(core.Obj); ok && len(legacy) > 0 {
					m = legacy
				}
			}
			if m == nil {
				m = core.Obj{}
			}
			db["albums"] = m
			if !dryRun {
				if j.Cancelled() {
					setAutoCancelled()
					return
				}
				mergeFiles, prefetched := LrcPathExists(dbSnapshot(), db, j.Cancelled)
				if !prefetched {
					setAutoCancelled()
					return
				}
				if j.Cancelled() {
					setAutoCancelled()
					return
				}
				// dry-run 不进入这里，因此不会写封面；正式提交前才统一落盘。
				res.FlushEmbeddedCovers()
				if err := store.ReplaceDBWithMerge(db, func(cur, next core.Obj) {
					MergeScanWithCurrentFiles(cur, next, scanStarted, mergeFiles)
				}); err != nil {
					j.LogP("error", "写入曲库失败，自动整理停止："+err.Error(),
						"auto_org_save_failed", core.Obj{"detail": err.Error()})
					j.SetStatus("error")
					return
				}
				scan.LibraryCache.Reset()
				// 与 StartScan / StartWatchScan 一致：本次可能写入了新的内嵌封面，
				// 必须清掉「无内嵌封面 / 读取失败」等负缓存，否则旧结论会继续
				// 让 /api/cover 走兜底或直接跳过新封面。
				scan.CoverClear()
			}
			// 全自动的跳过目录同样只在前端显示前 200 条，完整清单要留存；
			// dry-run 也会跳过目录，扫描诊断与是否写库无关，放在这里一并记录。
			SaveScanDiag(j.ID, j.Title, res.SkippedDirs, emptyRoots, res.BadRoots)
			snap = db
		}

		// 专辑级匹配：自动流程自己先做；失败不影响后续逐首兜底。
		if doAlbumMatch {
			if dryRun {
				j.LogC("info", "预检模式：跳过专辑匹配请求（不改专辑元数据）", "auto_organize_precheck")
			} else {
				if j.Cancelled() {
					setAutoCancelled()
					return
				}
				j.SetStage("匹配专辑", "正在匹配平台专辑…")
				ids := albumIDs
				if len(ids) == 0 {
					ids = uniqueAlbumIDs(source)
				}
				if len(ids) > 0 {
					items, failed := albummeta.ResolveAlbums(cfg, ids, false)
					if j.Cancelled() {
						setAutoCancelled()
						return
					}
					albumResolved, albumFailed = len(items), len(failed)
					j.LogP("info", fmt.Sprintf("专辑匹配：成功 %d 张，未匹配 %d 张；未匹配后续按单曲逐首匹配。",
						albumResolved, albumFailed),
						"auto_org_resolve_result", core.Obj{"ok": albumResolved, "bad": albumFailed})
				}
			}
		}

		tmap := core.Obj{}
		for _, t := range source {
			tmap[core.Str(t["id"])] = t
		}
		getRec := func(id string) core.Obj {
			if !dryRun {
				// 非预检模式只读当前曲库。改名/换路径后不能再用进入任务时的旧的
				// tmap，否则后续「统一格式」「标签」会按旧 ID/旧路径操作。
				return TrackByID(id)
			}
			if t, ok := tmap[id].(core.Obj); ok {
				return t
			}
			return nil
		}

		// 纯音乐：按名称识别后统一写占位歌词（预检不写）。
		refreshSource()
		if doInstrumental {
			j.SetStage("纯音乐", "正在处理纯音乐占位歌词…")
			pendingInst := []core.Obj{}
			pendingInstBase := []core.Obj{}
			for _, t := range source {
				if j.Cancelled() {
					break
				}
				if !inScope(t) {
					continue
				}
				if b, _ := t["instrumental"].(bool); b && core.Str(t["lrc_path"]) == "" {
					if dryRun {
						instrumentalDone++
						j.LogP("info", core.Str(t["name"])+"：预检可写纯音乐占位歌词",
							"inst_precheck", core.Obj{"name": core.Str(t["name"])})
						continue
					}
					rec := getRec(core.Str(t["id"]))
					if rec == nil {
						continue
					}
					// 任务运行期间人工改了标记或已经补了歌词，按当前记录为准。
					if b, _ := rec["instrumental"].(bool); !b || core.Str(rec["lrc_path"]) != "" {
						continue
					}
					base := CopyObj(rec)
					if p := fix.WritePlaceholder(rec); p != "" {
						rec["lrc_path"] = p
						rec["lrc_name"] = core.LrcNameOf(p)
						pendingInst = append(pendingInst, rec)
						pendingInstBase = append(pendingInstBase, base)
						j.LogP("info", core.Str(rec["name"])+"：已写纯音乐占位歌词",
							"inst_written", core.Obj{"name": core.Str(rec["name"])})
					} else {
						j.LogP("warn", core.Str(rec["name"])+"：纯音乐占位歌词写入失败（目录可能无写权限）",
							"inst_write_failed", core.Obj{"name": core.Str(rec["name"])})
					}
				}
			}
			if len(pendingInst) > 0 {
				if err := SaveTrackBatch(pendingInst, pendingInstBase); err != nil {
					saveFailed += len(pendingInst)
					j.LogP("error", fmt.Sprintf("纯音乐占位：%d 首曲库保存失败：%s", len(pendingInst), err.Error()),
						"inst_save_failed", core.Obj{"n": len(pendingInst), "detail": err.Error()})
				} else {
					instrumentalDone += len(pendingInst)
				}
			}
			if j.Cancelled() {
				setAutoCancelled()
				return
			}
		}

		// 下载：缺歌词 + 已有歌词但没有可用时间轴（平台有轴就补轴）。
		refreshSource()
		downloads := []string{}
		if doDownload {
			for _, t := range source {
				if !inScope(t) {
					continue
				}
				if b, _ := t["instrumental"].(bool); b {
					continue
				}
				if core.Str(t["lrc_path"]) == "" {
					downloads = append(downloads, core.Str(t["id"]))
					continue
				}
				if !fix.LyricLocked(t) && localTimelineMissing(t) {
					downloads = append(downloads, core.Str(t["id"]))
				}
			}
		}
		// 全自动管线天生是批量（整库/整范围跑），不做逐文件留底。
		if doDownload {
			j.SetStageC("下载", fmt.Sprintf("正在匹配 %d 首歌词…", len(downloads)), "lyrics_match_start", core.Obj{"n": len(downloads)})
			pendingDl := []core.Obj{}
			pendingDlBase := []core.Obj{}
			pendingGot, pendingAxis := 0, 0
			flushDl := func() {
				if len(pendingDl) == 0 {
					return
				}
				if err := SaveTrackBatch(pendingDl, pendingDlBase); err != nil {
					saveFailed += len(pendingDl)
					j.LogP("error", fmt.Sprintf("自动补歌词：%d 首曲库保存失败：%s", len(pendingDl), err.Error()),
						"auto_lyrics_save_failed", core.Obj{"n": len(pendingDl), "detail": err.Error()})
				} else {
					got += pendingGot
					axisGot += pendingAxis
				}
				pendingDl = nil
				pendingDlBase = nil
				pendingGot, pendingAxis = 0, 0
			}
			for i, id := range downloads {
				if j.Cancelled() {
					flushDl()
					setAutoCancelled()
					return
				}
				rec := getRec(id)
				if rec == nil {
					continue
				}
				// 队列是按旧快照筛出来的；真正下载前必须再按当前记录确认一次，
				// 防止把用户刚标记的纯音乐/已处理歌词或刚补好的歌词覆盖掉。
				if b, _ := rec["instrumental"].(bool); b {
					continue
				}
				if fix.LyricLocked(rec) {
					continue
				}
				if core.Str(rec["lrc_path"]) != "" && !localTimelineMissing(rec) {
					continue
				}
				base := CopyObj(rec)
				j.Tick(30+i*30/core.MaxInt(1, len(downloads)), core.Str(rec["name"]))
				pr := match.ChooseForTrack(rec, cfg, j.Logf)
				if pr != nil && pr.Err != nil {
					j.LogP("warn", core.Str(rec["name"])+"：平台取词失败（网络/风控），本次跳过，可重试："+pr.Err.Error(),
						"auto_lyrics_platform_failed", core.Obj{"name": core.Str(rec["name"]), "detail": pr.Err.Error()})
					continue
				}
				if pr == nil || pr.Text == "" {
					continue
				}
				parsed := core.ParseText(core.NormalizeText(pr.Text))
				if !parsed.HasTimeline || len(parsed.Entries) == 0 {
					j.LogP("warn", core.Str(rec["name"])+"：平台候选没有时间轴，跳过",
						"auto_lyrics_no_timeline", core.Obj{"name": core.Str(rec["name"])})
					continue
				}
				hadLrc := core.Str(rec["lrc_path"]) != ""
				if dryRun {
					plannedDownload++
					if hadLrc {
						j.LogP("info", fmt.Sprintf("%s：预检可补时间轴（%s，%s），未写入", core.Str(rec["name"]), pr.Cand.Source, pr.How),
							"auto_lyrics_precheck_timeline", core.Obj{"name": core.Str(rec["name"]), "source": pr.Cand.Source, "how": pr.How})
					} else {
						j.LogP("info", fmt.Sprintf("%s：预检可补歌词（%s，%s），未写入", core.Str(rec["name"]), pr.Cand.Source, pr.How),
							"auto_lyrics_precheck", core.Obj{"name": core.Str(rec["name"]), "source": pr.Cand.Source, "how": pr.How})
					}
					continue
				}
				if _, lines, err := fix.SaveLyricWithOptions(rec, pr.Text, false, lyricOpt); err == nil {
					lrcPath := core.Str(rec["lrc_path"])
					if lrcPath == "" {
						lrcPath = strings.TrimSuffix(core.Str(rec["path"]), filepath.Ext(core.Str(rec["path"]))) + ".lrc"
					}
					rec["lrc_path"] = lrcPath
					rec["lrc_name"] = filepath.Base(lrcPath)
					fresh := RecheckTrack(rec, lrcPath, cfg)
					ApplyLyricReview(fresh, pr)
					pendingDl = append(pendingDl, fresh)
					pendingDlBase = append(pendingDlBase, base)
					pendingGot++
					if hadLrc {
						pendingAxis++
					}
					action := "补歌词"
					actionCode := "auto_lyrics_written"
					if hadLrc {
						action = "补时间轴"
						actionCode = "auto_lyrics_written_axis"
					}
					j.LogP("info", fmt.Sprintf("%s：%s写入 %d 行（%s，%s）", core.Str(rec["name"]), action, lines, pr.Cand.Source, pr.How),
						actionCode, core.Obj{"name": core.Str(rec["name"]), "lines": lines, "source": pr.Cand.Source, "how": pr.How})
				} else {
					downloadFailed++
					j.LogP("warn", fmt.Sprintf("%s：%s", core.Str(rec["name"]), err.Error()),
						"auto_lyrics_item_warn", core.Obj{"name": core.Str(rec["name"]), "detail": err.Error()})
				}
			}
			flushDl()
			if j.Cancelled() {
				setAutoCancelled()
				return
			}
		}

		if doLocalFix {
			j.SetStage("修复", "正在执行本地修复…")
			fixSource := TrackList()
			if dryRun {
				fixSource = source
			}
			if scoped {
				var keep []core.Obj
				for _, t := range fixSource {
					if inScope(t) {
						keep = append(keep, t)
					}
				}
				fixSource = keep
			}
			var fixTargets []string
			for _, t := range fixSource {
				if inScope(t) && hasLocalActions(t, cfg) {
					fixTargets = append(fixTargets, core.Str(t["id"]))
				}
			}
			pendingFix := []core.Obj{}
			pendingFixBase := []core.Obj{}
			flushFix := func() {
				if len(pendingFix) == 0 {
					return
				}
				nextScopeIDs := RenamedScopeIDs(trackIDs, pendingFix)
				if err := SaveTrackBatch(pendingFix, pendingFixBase); err != nil {
					saveFailed += len(pendingFix)
					j.LogP("error", fmt.Sprintf("自动修复：%d 首曲库保存失败：%s", len(pendingFix), err.Error()),
						"auto_fix_save_failed", core.Obj{"n": len(pendingFix), "detail": err.Error()})
				} else {
					fixed += len(pendingFix)
					trackIDs = nextScopeIDs
				}
				pendingFix = nil
				pendingFixBase = nil
			}
			for i, id := range fixTargets {
				if j.Cancelled() {
					flushFix()
					setAutoCancelled()
					return
				}
				rec := getRec(id)
				if rec == nil {
					continue
				}
				base := CopyObj(rec)
				j.Tick(60+i*10/core.MaxInt(1, len(fixTargets)), core.Str(rec["name"]))
				var issueForAction = func(a string) core.Obj {
					for _, is := range scan.IssueList(rec) {
						if core.Str(is["fix"]) == a {
							return is
						}
					}
					return core.Obj{}
				}
				acts := []string{}
				for _, is := range scan.IssueList(rec) {
					fix := core.Str(is["fix"])
					if fix == "" || fix == "download_lyric" {
						continue
					}
					if b, _ := is["manual"].(bool); b {
						continue
					}
					// 整理落位的文件，路径是按标签算出来的：标签可以改，但文件名不能
					// 由自动流程改——自动改名只动文件名不动目录，会让目录和文件名的
					// 口径分裂。
					if (ownedErr != nil || pathOwned(ownedPaths, rec)) && fix == "rename_audio" {
						continue
					}
					if fix == "rename_audio" {
						if on, _ := cfg["rename_audio_with_lrc"].(bool); !on {
							continue
						}
					}
					if fix == "fix_tags" && !doTagFix {
						continue
					}
					// 简繁只按用户选择执行；中英选“标准”时不整理。
					if fix == "to_simplified" && lyricOpt.Zh != "t2s" {
						continue
					}
					if fix == "to_traditional" && lyricOpt.Zh != "s2t" {
						continue
					}
					if fix == "merge_bilingual" && lyricOpt.Bi == "std" {
						continue
					}
					if !contains(acts, fix) {
						acts = append(acts, fix)
					}
				}
				details := []string{}
				for _, a := range acts {
					if _, ok := fix.ActionLabels[a]; !ok {
						continue
					}
					msg, err := fix.RunActionWithOptions(rec, a, issueForAction(a), dryRun, lyricOpt)
					if err != nil {
						// 「本来就是目标状态」不是问题：与全自动路径（ErrNoChange 不计
						// applied 也不刷 warn）保持一致，避免日志噪音看着像出错。
						if errors.Is(err, fix.ErrNoChange) {
							continue
						}
						j.LogP("warn", fmt.Sprintf("%s · %s：%s", core.Str(rec["name"]), fix.ActionLabels[a], err.Error()),
							"auto_fix_item_warn", core.Obj{"name": core.Str(rec["name"]), "action": fix.ActionLabels[a], "action_code": a, "detail": err.Error()})
						continue
					}
					details = append(details, msg)
				}
				if len(details) > 0 {
					j.LogP("info", core.Str(rec["name"])+"："+strings.Join(details, "；"),
						"auto_fix_item_done", core.Obj{"name": core.Str(rec["name"]), "details": strings.Join(details, "；")})
					if !dryRun {
						fresh := RecheckTrack(rec, core.Str(rec["lrc_path"]), cfg)
						fix.ApplyManual(fresh, fix.ManualOf(rec), nil)
						pendingFix = append(pendingFix, fresh)
						pendingFixBase = append(pendingFixBase, base)
					} else {
						fixed++
					}
				}
			}
			flushFix()
			if j.Cancelled() {
				setAutoCancelled()
				return
			}
			if !dryRun {
				// 修复阶段可能改名/换路径；后续阶段和最终统计都必须使用新 ID。
				refreshSource()
				fixSource = TrackList()
				if scoped {
					var keep []core.Obj
					for _, t := range fixSource {
						if inScope(t) {
							keep = append(keep, t)
						}
					}
					fixSource = keep
				}
			}

			// 终处理：范围内已有歌词统一执行简繁 / 中英模式 / 抬头补齐。
			j.SetStage("统一格式", "正在统一简繁、双语与歌词抬头…")
			pendingFmt := []core.Obj{}
			pendingFmtBase := []core.Obj{}
			flushFmt := func() {
				if len(pendingFmt) == 0 {
					return
				}
				if err := SaveTrackBatch(pendingFmt, pendingFmtBase); err != nil {
					saveFailed += len(pendingFmt)
					j.LogP("error", fmt.Sprintf("格式统一：%d 首曲库保存失败：%s", len(pendingFmt), err.Error()),
						"format_save_failed", core.Obj{"n": len(pendingFmt), "detail": err.Error()})
				} else {
					formatted += len(pendingFmt)
				}
				pendingFmt = nil
				pendingFmtBase = nil
			}
			for i, t := range fixSource {
				if j.Cancelled() {
					flushFmt()
					setAutoCancelled()
					return
				}
				rec := getRec(core.Str(t["id"]))
				if rec == nil || core.Str(rec["lrc_path"]) == "" || fix.LyricLocked(rec) {
					continue
				}
				if b, _ := rec["instrumental"].(bool); b {
					continue
				}
				base := CopyObj(rec)
				j.Tick(70+i*10/core.MaxInt(1, len(fixSource)), core.Str(rec["name"]))
				changed, err := FinalizeLocalLyric(rec, lyricOpt, dryRun)
				if err != nil {
					j.LogP("warn", core.Str(rec["name"])+" · 统一格式："+err.Error(),
						"format_item_error", core.Obj{"name": core.Str(rec["name"]), "detail": err.Error()})
					continue
				}
				if changed {
					suffix := ""
					if dryRun {
						suffix = "（预检）"
					}
					doneCode := "format_item_done"
					if dryRun {
						doneCode = "format_item_precheck"
					}
					j.LogP("info", core.Str(rec["name"])+"：已按简繁/中英/抬头设置统一"+suffix,
						doneCode, core.Obj{"name": core.Str(rec["name"])})
					if !dryRun {
						fresh := RecheckTrack(rec, core.Str(rec["lrc_path"]), cfg)
						fix.ApplyManual(fresh, fix.ManualOf(rec), nil)
						pendingFmt = append(pendingFmt, fresh)
						pendingFmtBase = append(pendingFmtBase, base)
					} else {
						formatted++
					}
				}
			}
			flushFmt()
			if j.Cancelled() {
				setAutoCancelled()
				return
			}
		}

		if doTagFix {
			j.SetStage("标签", "正在刮削专辑标签与封面…")
			var tagSaveFailed int
			var tagCancelled bool
			var tagSource []core.Obj
			if dryRun {
				tagSource = source
			} else {
				tagSource = TrackList()
				if scoped {
					var keep []core.Obj
					for _, t := range tagSource {
						if inScope(t) {
							keep = append(keep, t)
						}
					}
					tagSource = keep
				}
			}
			j.Tick(80, "正在刮削标签与封面…")
			// 全自动的 total 是 100 百分比，标签刮削内部按曲目序号 Tick 会让进度倒退；
			// 这里只展示阶段消息，完成时统一推到 100。
			// 传 j 而不是 nil：nil 会让刮削跳过所有逐曲取消检查，用户点了取消
			// 之后标签、封面和曲库更新还会一路写到整批结束。
			// 标签阶段占 80–100：内部 Tick 必须映射到这段，按曲目序号直接 Tick
			// 会让总进度从 80 倒退，曲目数超过 100 时还会越过 100。
			tagged, covers, tagSaveFailed, tagCancelled = albummeta.ScrapeAudioTagsRange(j, cfg, tagSource, inScope, getRec, dryRun, 80, 100)
			saveFailed += tagSaveFailed
			if tagCancelled || j.Cancelled() {
				setAutoCancelled()
				return
			}
		}

		scopeTracks := 0
		for _, t := range source {
			if inScope(t) {
				scopeTracks++
			}
		}
		scopeLabel := "曲库"
		if scoped {
			if len(trackIDs) > 0 {
				scopeLabel = fmt.Sprintf("选中 %d 首", len(trackIDs))
			} else {
				scopeLabel = fmt.Sprintf("选中 %d 张专辑", len(albumIDs))
			}
		}
		// done_ids 与 scope_ids 分开：scope_ids 是本轮「试过」的全部曲目（下载/写库
		// 失败的也在内，记账要靠它推进重试次数），done_ids 只留任务结束时真的
		// 不再需要处理的曲目，供自动刮削汇报「完成几首」。
		doneIDs := []string{}
		for _, id := range trackIDs {
			rec := getRec(id)
			if rec == nil {
				continue
			}
			if !AutoNeedsAction(rec) {
				doneIDs = append(doneIDs, id)
			}
		}
		j.SetSummary(core.Obj{"tracks": scopeTracks, "downloaded": got, "axis_downloaded": axisGot,
			"planned_download": plannedDownload, "fixed": fixed, "formatted": formatted,
			"instrumental": instrumentalDone, "album_resolved": albumResolved, "album_failed": albumFailed,
			"tagged": tagged, "covers": covers, "save_failed": saveFailed, "download_failed": downloadFailed,
			"stats": snap["stats"], "scope_ids": append([]string(nil), trackIDs...), "done_ids": doneIDs,
			"dry_run": dryRun, "tag_fix": doTagFix,
			"zh": lyricOpt.Zh, "bi": lyricOpt.Bi, "album_match": doAlbumMatch, "scope": scopeLabel})
		msg := fmt.Sprintf("%s Total %d 首，新补歌词 %d 首（其中补时间轴 %d 首），本地修复 %d 首，格式统一 %d 首，标签 %d 首 / 封面 %d 首",
			scopeLabel, scopeTracks, got, axisGot, fixed, formatted, tagged, covers)
		if downloadFailed > 0 {
			msg += fmt.Sprintf("，歌词写入失败 %d 首", downloadFailed)
		}
		if saveFailed > 0 {
			msg += fmt.Sprintf("，曲库保存失败 %d 首", saveFailed)
		}
		if dryRun {
			msg = fmt.Sprintf("%s Total %d 首，预检可补歌词 %d 首，可本地修复 %d 首，可统一格式 %d 首（未写入任何文件）",
				scopeLabel, scopeTracks, plannedDownload, fixed, formatted)
		}
		j.Tick(100, "")
		scopeCode := "library"
		scopeN := 0
		if len(trackIDs) > 0 {
			scopeCode, scopeN = "tracks", len(trackIDs)
		} else if len(albumIDs) > 0 {
			scopeCode, scopeN = "albums", len(albumIDs)
		}
		code := "auto_all_done"
		if dryRun {
			code = "auto_all_done_precheck"
		}
		j.SetStageC("完成", msg, code, core.Obj{
			"scope_code": scopeCode, "scope_n": scopeN, "tracks": scopeTracks,
			"lyrics": got, "axis": axisGot, "fixed": fixed, "formatted": formatted,
			"tags": tagged, "covers": covers, "lyrics_failed": downloadFailed, "save_failed": saveFailed,
			"precheck_lyrics": plannedDownload,
		})
		releaseSlots()
		j.SetStatus("done")
	})
}

func RenamedScopeIDs(ids []string, recs []core.Obj) []string {
	out := append([]string(nil), ids...)
	for _, rec := range recs {
		prev, next := core.Str(rec["prev_id"]), core.Str(rec["id"])
		if prev == "" || next == "" || prev == next {
			continue
		}
		for i, id := range out {
			if id == prev {
				out[i] = next
			}
		}
	}
	return out
}

func boolReq(req core.Obj, key string, def bool) bool {
	if b, ok := req[key].(bool); ok {
		return b
	}
	return def
}

func uniqueAlbumIDs(tracks []core.Obj) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range tracks {
		id := core.Str(t["album_id"])
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// localTimelineMissing 判断已有 .lrc 是否真的没有可用时间轴。
func localTimelineMissing(t core.Obj) bool {
	p := core.Str(t["lrc_path"])
	if p == "" {
		return true
	}
	text, _, err := fix.ReadLrcText(p)
	if err != nil {
		return false
	}
	parsed := core.ParseText(core.NormalizeText(text))
	if !parsed.HasTimeline || len(parsed.Entries) == 0 {
		return true
	}
	for _, e := range parsed.Entries {
		if e.Start > 0.05 {
			return false
		}
	}
	return true
}

func hasLocalActions(t core.Obj, cfg core.Obj) bool {
	renameOn, _ := cfg["rename_audio_with_lrc"].(bool)
	for _, is := range scan.IssueList(t) {
		fix := core.Str(is["fix"])
		if fix == "" || fix == "download_lyric" {
			continue
		}
		if b, _ := is["manual"].(bool); b {
			continue
		}
		if fix == "rename_audio" && !renameOn {
			continue
		}
		return true
	}
	return false
}

func StartQuickFix(req core.Obj) *Job {
	codes := parseStringList(req["codes"])
	if c := core.Str(req["code"]); c != "" && len(codes) == 0 {
		codes = []string{c}
	}
	var ids []string
	albumIDs := parseStringList(req["album_ids"])
	artistIDs := parseStringList(req["artist_ids"])
	explicit := parseStringList(req["ids"]) // 曲目列表中勾选后一键修复：只动这些曲目
	if len(explicit) == 0 && len(albumIDs) == 0 && len(artistIDs) == 0 {
		j := NewJob("批量修复", "fix")
		return Default.Submit(j, func(j *Job) {
			j.SetStatus("error")
			j.LogC("error", "没有指定曲目、专辑或歌手范围，已拒绝全库修复", "fix_no_scope")
		})
	}
	for _, t := range TrackList() {
		if len(explicit) > 0 && !contains(explicit, core.Str(t["id"])) {
			continue
		}
		if len(albumIDs) > 0 && !contains(albumIDs, core.Str(t["album_id"])) {
			continue
		}
		if len(artistIDs) > 0 && !contains(artistIDs, core.Str(t["artist_id"])) {
			continue
		}
		for _, is := range scan.IssueList(t) {
			if contains(codes, core.Str(is["code"])) || len(codes) == 0 {
				ids = append(ids, core.Str(t["id"]))
				break
			}
		}
	}
	if len(ids) == 0 {
		j := NewJob("批量修复", "fix")
		return Default.Submit(j, func(j *Job) {
			j.SetStatus("error")
			j.LogC("error", "所选范围内没有匹配的问题，未执行修复（不会回退到全库）", "fix_no_matches")
		})
	}
	req2 := core.Obj{"ids": ids, "dry_run": false}
	acts := []string{}
	for _, c := range codes {
		if a := fix.CodeActions[c]; a != "" && !contains(acts, a) {
			acts = append(acts, a)
		}
	}
	if len(acts) > 0 {
		req2["actions"] = acts // 菜单里的「双语修复」只做双语整理，不再顺带修其它问题
	} else if len(codes) > 0 {
		j := NewJob("批量修复", "fix")
		return Default.Submit(j, func(j *Job) {
			j.SetStatus("error")
			j.LogC("error", "所选问题没有本地自动修复动作（如缺歌词/无时间轴需走「下载歌词」），未执行修复；不会回退到全库", "fix_no_local_action")
		})
	}
	if _, ok := req["dry_run"]; ok {
		req2["dry_run"] = req["dry_run"]
	}
	for _, k := range []string{"zh", "zh_convert", "bi", "fill_meta"} {
		if v, ok := req[k]; ok {
			req2[k] = v
		}
	}
	return StartFix(req2, "批量修复")
}

// rollbackRenamed 在改名动作之后、曲库保存失败时把磁盘搬回原位。
// base 是动作前的记录，fresh 是动作后的记录；只有路径确实变了才动文件。
// 返回 true 表示要么没改名、要么已成功回滚。
func rollbackRenamed(base, fresh core.Obj) bool {
	bp, fp := core.Str(base["path"]), core.Str(fresh["path"])
	ok := true
	if bp != "" && fp != "" && filepath.Clean(bp) != filepath.Clean(fp) {
		if _, err := os.Stat(fp); err == nil {
			if _, err := os.Stat(bp); err != nil {
				if err := os.Rename(fp, bp); err != nil {
					Logf("ERROR", "Rename rollback failed: "+fp+" → "+bp+"："+err.Error())
					ok = false
				}
			} else {
				// 原位又出现了同名文件（别处刚放进来），不能覆盖，只能报错。
				Logf("ERROR", "Rename rollback abandoned: a same-name file already exists at the original path "+bp)
				ok = false
			}
		} else {
			ok = false
		}
		if ok {
			if led, err := intake.Default(); err == nil {
				if _, serr := led.RelocateChecked(fp, bp); serr != nil {
					Logf("WARN", "Failed to update the intake ledger after rename rollback: "+serr.Error())
				}
			}
		}
	}
	bl, fl := core.Str(base["lrc_path"]), core.Str(fresh["lrc_path"])
	if ok && bl != "" && fl != "" && filepath.Clean(bl) != filepath.Clean(fl) {
		if _, err := os.Stat(fl); err == nil {
			if _, err := os.Stat(bl); err != nil {
				if err := os.Rename(fl, bl); err != nil {
					Logf("WARN", "Lyrics rename rollback failed: "+fl+" → "+bl+": "+err.Error())
				}
			}
		}
	}
	return ok
}
