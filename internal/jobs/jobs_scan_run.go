package jobs

// 扫描任务的启动与进度回报。
import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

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
