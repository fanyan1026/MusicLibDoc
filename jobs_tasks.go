package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// emptyScanBlocked 判断本次扫描是否该被「空扫描保护」拦下：一首都没扫到、
// 但原曲库非空，通常意味着挂载空 / 排除规则过严 / 存储池内容未同步，
// 此时绝不能用空结果替换整库，否则曲目、人工标记与歌词关联全部丢失。
func emptyScanBlocked(found, previous int) bool {
	return found == 0 && previous > 0
}

// mergeScanWithCurrent 在扫描结果落盘前，把扫描期间用户通过 HTTP 做的手工
// 修改合并进新曲库。扫描本身耗时，如果直接整库替换，这段时间内保存的专辑
// 匹配、人工标记、核对结论会被扫描开始时的旧快照覆盖。
//
// 这个版本保留给测试和没有预取文件状态的调用方：路径判断会直接 stat。
// 生产扫描走 mergeScanWithCurrentFiles，文件存在性在写锁外预取。
func mergeScanWithCurrent(cur, next Obj, startedAt int64) {
	mergeScanWithCurrentFiles(cur, next, startedAt, nil)
}

// mergeScanWithCurrentFiles 与上一版本相同，但 current 侧歌词路径是否存在由
// precomputed 提供。ReplaceDBWithMerge 在写锁内调用本函数，NAS 上逐首 stat
// 会卡住 /api/status 和列表读取，所以生产扫描必须在拿锁前把路径状态查好。
func mergeScanWithCurrentFiles(cur, next Obj, startedAt int64, fileExists map[string]bool) {
	curTracks := dbTracks(cur)
	nextTracks := dbTracks(next)
	// 旧库 cover_embedded 存 base64 膨胀 JSON；merge 前清掉两边，
	// 避免 Marshal 峰值内存爆高（已知用户 8GB+）。
	// 封面数据已在 flushEmbeddedCovers 落地文件，track 只保留 cover_embedded_path。
	for _, v := range curTracks {
		if o, ok := v.(Obj); ok {
			delete(o, "cover_embedded")
		}
	}
	for _, v := range nextTracks {
		if o, ok := v.(Obj); ok {
			delete(o, "cover_embedded")
		}
	}
	for id, nv := range nextTracks {
		nt, ok := nv.(Obj)
		if !ok {
			continue
		}
		ct, ok := curTracks[id].(Obj)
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
		lp := str(ct["lrc_path"])
		np := str(nt["lrc_path"])
		if lp != "" && lp != np {
			// fileExists 由扫描任务在写锁外预查；nil 时保留旧行为（直接 stat），
			// 仅用于测试。预查表里没有的当前路径，只有扫描开始后被编辑过才认为
			// 存在：这类路径是快照之后新写入的，不能再回锁内补 stat。
			curExists := false
			if fileExists != nil {
				if v, ok := fileExists[lp]; ok {
					curExists = v
				} else {
					curExists = int64(numOr(ct["edited_at"], 0)) >= startedAt
				}
			} else {
				curExists = regularFileExists(lp)
			}
			keepCurrent := curExists && int64(numOr(ct["edited_at"], 0)) >= startedAt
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
				nt["lrc_name"] = lrcNameOf(lp)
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
		// 歌词写入/改名会更新 edited_at；此时当前记录的 sig、mtime、内嵌歌词和
		// 标签可写性都对应新文件，扫描快照里的是旧值，不能覆盖。
		if int64(numOr(ct["edited_at"], 0)) >= startedAt {
			for _, k := range []string{"sig", "mtime", "inline_key", "tag_writable"} {
				if v, exists := ct[k]; exists {
					nt[k] = v
				} else {
					delete(nt, k)
				}
			}
		}
	}
	// 专辑元数据按键合并：扫描快照里的老值不能被写回，当前库里的手工匹配优先。
	curAlbums, _ := cur["albums"].(Obj)
	if len(curAlbums) == 0 {
		if legacy, ok := cur["album_meta"].(Obj); ok && len(legacy) > 0 {
			curAlbums = legacy
		}
	}
	nextAlbums, _ := next["albums"].(Obj)
	if nextAlbums == nil {
		nextAlbums = Obj{}
	}
	for k, v := range curAlbums {
		nextAlbums[k] = v
	}
	next["albums"] = nextAlbums
}

func trackTouchedSince(rec Obj, since int64) bool {
	if since <= 0 {
		return false
	}
	if int64(numOr(rec["flags_at"], 0)) >= since || int64(numOr(rec["edited_at"], 0)) >= since {
		return true
	}
	for _, k := range []string{"verify", "compare"} {
		if v, ok := rec[k].(Obj); ok && int64(numOr(v["at"], 0)) >= since {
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

// lrcPathExists 在写锁外为“路径发生变化”的曲目预查歌词文件是否存在。
// ReplaceDBWithMerge 的合并回调持写锁运行，不能在回调里逐首 stat NAS 路径。
//
// 只查 lp != np 的曲目：路径没变时合并逻辑根本不会读取预查表，全量 stat
// 会让增量扫描凭空多出约 2N 次 NAS I/O。cancelled 在每个路径检查前调用，
// 用户取消后不再继续把几千次 stat 跑完。
func lrcPathExists(snap Obj, extra Obj, cancelled func() bool) (map[string]bool, bool) {
	out := map[string]bool{}
	if extra == nil {
		return out, true
	}
	curTracks := dbTracks(snap)
	nextTracks := dbTracks(extra)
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
		nt, ok := nv.(Obj)
		if !ok {
			continue
		}
		ct, ok := curTracks[id].(Obj)
		if !ok {
			continue
		}
		lp := str(ct["lrc_path"])
		np := str(nt["lrc_path"])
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
func jobConfig(j *Job) (Obj, func()) {
	cfg := loadConfig()
	if j == nil {
		return cfg, func() {}
	}
	return provider.WithCtx(cfg, j.Context())
}

// scanJobBusy 是扫描槽位的原子占位。原先 /api/scan 先 activeByKind 再
// startScan，两个并发请求可以同时通过检查；自动刮削也有同样的检查-提交间隙。
// startScan 用 CAS 抢槽位，抢不到直接返回 nil，保证同一时刻只有一个扫描
// 任务（包括排队中的扫描）占用队列，调用方按 nil 返回 409/跳过本轮。
var scanJobBusy atomic.Bool

// autoJobBusy 保证同一时刻只有一个全自动任务。全自动也会占扫描槽位，
// 因此它与扫描、其它全自动任务互斥，避免并行扫描/并行写同一批 .lrc。
var autoJobBusy atomic.Bool

func startScan(prevDB Obj, full bool, title string, bi string) *Job {
	_ = prevDB
	if !scanJobBusy.CompareAndSwap(false, true) {
		return nil
	}
	j := newJob(orDefault(title, "扫描曲库"), "scan")
	j.holdsScanSlot.Store(true)
	return jm.submit(j, func(j *Job) {
		// 槽位释放必须幂等：完成时为了让自动刮削立刻接上会提前释放一次，
		// defer 还会再执行；若无条件 Store(false)，旧任务会把刚被新扫描
		// 抢到的槽位再次清掉，导致第三个扫描并发进入。
		var slotReleased atomic.Bool
		releaseSlot := func() {
			if slotReleased.CompareAndSwap(false, true) {
				scanJobBusy.Store(false)
			}
		}
		defer releaseSlot()
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		if m := normalizeBiMode(bi); m != "std" {
			cfg["bi"] = m
		}
		dirs := musicDirs(cfg)
		if len(dirs) == 0 {
			j.Logf("warn", "还没有配置音乐目录")
			j.SetStatus("error")
			return
		}
		scanStarted := time.Now().Unix()
		snap := dbSnapshot()
		j.SetStage("扫描", "正在发现音频与歌词…")
		if full {
			j.Logf("info", "全量模式：忽略曲库缓存，逐首重新读取标签与歌词")
		} else {
			j.Logf("info", "增量模式：音频与歌词都没改动的曲目沿用上次结论")
		}
		res := scanLibrary(cfg, snap, full, func(i, total int, msg string) {
			if total > 0 {
				j.SetTotal(total)
			}
			j.Tick(i, msg)
			if i%10 == 0 {
				j.SetStage("检测", msg)
			}
		}, j.Cancelled)
		if j.Cancelled() || res.Stopped {
			j.Logf("warn", "扫描已取消，曲库未改动")
			j.SetStatus("cancelled")
			return
		}
		// 有音乐目录不可访问时，本次结果是残缺的：绝不能用它整库替换，
		// 否则挂载点/存储池临时离线会把该目录下所有曲目从曲库删掉。
		if len(res.BadRoots) > 0 {
			j.Logf("error", "以下音乐目录不可访问，已停止，曲库未改动："+strings.Join(res.BadRoots, "；"))
			j.SetSummary(Obj{"error": "音乐目录不可访问，曲库未改动", "bad_roots": res.BadRoots})
			j.SetStatus("error")
			return
		}
		db := Obj{"tracks": Obj{}}
		tmap := Obj{}
		oldStats := ScanResult{}
		_ = oldStats
		prevTracks := dbTracks(snap)
		for _, t := range res.Tracks {
			tmap[str(t["id"])] = t
		}
		// scanLibrary 每次重建曲目对象；自动刮削基线必须跨扫描保留，否则每次扫描
		// 都会把整库当成“新增”重新处理。
		for id, tv := range tmap {
			t, _ := tv.(Obj)
			old, _ := prevTracks[id].(Obj)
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
		meta, _ := snap["albums"].(Obj)
		if len(meta) == 0 {
			if legacy, ok := snap["album_meta"].(Obj); ok && len(legacy) > 0 {
				meta = legacy
			}
		}
		if meta == nil {
			meta = Obj{}
		}
		db["albums"] = meta
		// 空扫描保护：目录存在却扫到 0 首（挂载空、排除规则过严、存储池内容
		// 尚未同步）时绝不能用空 tmap 替换整库，否则曲目、人工标记与歌词关联全丢。
		if emptyScanBlocked(len(tmap), len(prevTracks)) {
			j.Logf("error", fmt.Sprintf("本次扫描 0 首，但原曲库有 %d 首；已停止，曲库未改动。请检查音乐目录、排除规则或存储池挂载", len(prevTracks)))
			j.SetSummary(Obj{"error": "空扫描保护：曲库未改动", "found": 0, "previous": len(prevTracks)})
			j.SetStatus("error")
			return
		}
		db["updated"] = time.Now().Unix()
		// 先把路径发生变化的歌词在写锁外查完，再进写锁；合并回调里不再做 NAS stat。
		mergeFiles, prefetched := lrcPathExists(dbSnapshot(), db, j.Cancelled)
		if !prefetched {
			j.Logf("warn", "扫描已取消，曲库未改动")
			j.SetStatus("cancelled")
			return
		}
		// 预查可能耗时；在提交写库前再检查一次取消，避免用户刚点取消时
		// 曲库仍被替换成扫描结果。
		if j.Cancelled() {
			j.Logf("warn", "扫描已取消，曲库未改动")
			j.SetStatus("cancelled")
			return
		}
		if err := store.ReplaceDBWithMerge(db, func(cur, next Obj) {
			mergeScanWithCurrentFiles(cur, next, scanStarted, mergeFiles)
		}); err != nil {
			j.Logf("error", "写入曲库失败："+err.Error())
			j.SetStatus("error")
			return
		}
		libraryCache.Reset()
		coverClear()
		j.Tick(len(res.Tracks), "完成")
		j.SetStage("完成", fmt.Sprintf("曲目 %d / 缺歌词 %d / 严重 %d / 警告 %d（重检 %d · 复用 %d%s）",
			len(res.Tracks), cfgInt(res.Stats, "missing"), cfgInt(res.Stats, "bad"), cfgInt(res.Stats, "warn"),
			cfgInt(res.Stats, "checked"), cfgInt(res.Stats, "reused"), map[bool]string{true: " · 全量", false: ""}[full]))
		// 前端任务条按 summary.reused / checked / full 展示，必须平铺返回，
		// 只塞在 stats 里页面读不到（之前完成时看起来“什么都没做”就是这里）。
		j.SetSummary(Obj{
			"tracks": len(res.Tracks), "stats": res.Stats, "orphans": len(res.Orphans),
			"reused": cfgInt(res.Stats, "reused"), "checked": cfgInt(res.Stats, "checked"),
			"added": added, "removed": removed, "instrumental": cfgInt(res.Stats, "instrumental"),
			"full": full, "dry_run": false,
		})
		// 任务状态置 done 时自动刮削会立刻接着启动全自动；先释放扫描槽位，
		// 避免它看到 done 后抢不到槽位而白跳过一轮。releaseSlot 幂等，
		// defer 不会把之后新任务抢到的槽位清掉。
		releaseSlot()
		j.SetStatus("done")
	})
}

func startFix(req Obj, title string) *Job {
	j := newJob(orDefault(title, "修复歌词"), "fix")
	ids := parseStringList(req["ids"])
	hadIDs := req["ids"] != nil
	actions := parseStringList(req["actions"])
	forceActions := parseStringList(req["force_actions"])
	lyricOpt := lyricOptionsFromReq(req)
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
	return jm.submit(j, func(j *Job) {
		targets := ids
		if len(targets) == 0 && hadIDs {
			j.SetStage("失败", "勾选的曲目已经不在曲库，已停止")
			j.SetSummary(Obj{"error": "ids 没有对应曲目"})
			j.SetStatus("error")
			return
		}
		if len(targets) == 0 {
			for _, t := range trackList() {
				targets = append(targets, str(t["id"]))
			}
		}
		j.SetTotal(len(targets))
		applied := []interface{}{}
		skipped := []interface{}{}
		failed := []interface{}{}
		// 批量保存：逐首 saveTrackChecked 每次都会序列化并原子重写整个
		// tracks.json，几千首时写盘量是 O(N²)。这里先收集 fresh 记录，
		// 在循环末尾用一次 saveTracks 落盘；失败则整批计入 failed。
		pendingFresh := []Obj{}
		pendingBase := []Obj{}
		pendingApplied := []interface{}{}
		flushPending := func() {
			if len(pendingFresh) == 0 {
				return
			}
			if err := saveTrackBatch(pendingFresh, pendingBase); err != nil {
				j.Logf("error", fmt.Sprintf("修复结果：%d 首曲库保存失败：%s", len(pendingFresh), err.Error()))
				for _, item := range pendingApplied {
					row, _ := item.(Obj)
					failed = append(failed, Obj{"id": row["id"], "action": "save", "reason": "歌词已处理，但曲库保存失败"})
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
			j.SetSummary(Obj{"applied": applied, "skipped": skipped, "failed": failed,
				"dry_run": dryRun, "cancelled": true})
			j.SetStatus("cancelled")
		}
		backupDir := ""
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		cfg["bi"] = lyricOpt.Bi
		if cfgBool(cfg, "auto_backup") && !dryRun {
			backupDir = newBackupDir()
			j.Logf("info", "本次改动会备份到 "+filepath.Base(backupDir))
		}
		for i, id := range targets {
			if j.Cancelled() {
				cancel()
				return
			}
			rec := trackByID(id)
			if rec == nil {
				skipped = append(skipped, Obj{"id": id, "reason": "曲目不在曲库里"})
				j.Tick(i+1, id)
				continue
			}
			base := copyObj(rec)
			j.Tick(i+1, str(rec["name"]))
			done := map[string]string{}
			details := []string{}
			acts := []string{}
			// 自建请求：只做请求里的动作
			if len(actions) > 0 {
				for _, a := range actions {
					if _, ok := actionLabels[a]; ok {
						acts = append(acts, a)
					}
				}
			} else {
				for _, is := range issueList(rec) {
					fix := str(is["fix"])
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
			// issueList 返回的是曲库内的共享 map；必须深拷贝后再写入 overwrite，
			// 否则预检也会污染内存曲库，且与其它 goroutine 构成无锁 map 读写。
			var issueForAction = func(a string) Obj {
				for _, is := range issueList(rec) {
					if str(is["fix"]) == a {
						return is
					}
				}
				return Obj{}
			}
			for _, a := range acts {
				if done[a] != "" {
					continue
				}
				isReq := cloneObj(issueForAction(a))
				if overwrite {
					isReq["overwrite"] = true
				}
				msg, err := runActionWithOptions(rec, a, isReq, dryRun, backupDir, lyricOpt)
				if err != nil {
					if dryRun {
						j.Logf("warn", fmt.Sprintf("%s · %s：%s", str(rec["name"]), actionLabels[a], err.Error()))
						skipped = append(skipped, Obj{"id": id, "action": a, "reason": err.Error()})
					} else {
						j.Logf("error", fmt.Sprintf("%s · %s：%s", str(rec["name"]), actionLabels[a], err.Error()))
						failed = append(failed, Obj{"id": id, "action": a, "reason": err.Error()})
					}
					done[a] = "fail"
					continue
				}
				done[a] = "ok"
				details = append(details, msg)
			}
			if len(details) > 0 {
				j.Logf("info", str(rec["name"])+"："+strings.Join(details, "；"))
				row := Obj{"id": id, "name": str(rec["name"]), "details": strings.Join(details, "；")}
				if dryRun {
					applied = append(applied, row)
				} else {
					fresh := recheckTrack(rec, str(rec["lrc_path"]), cfg)
					applyManual(fresh, manualOf(rec), nil)
					pendingFresh = append(pendingFresh, fresh)
					pendingBase = append(pendingBase, base)
					pendingApplied = append(pendingApplied, row)
				}
			}
		}
		flushPending()
		j.SetSummary(Obj{"applied": applied, "skipped": skipped, "failed": failed, "dry_run": dryRun})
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
		j.SetStage("完成", msg)
		j.SetStatus("done")
	})
}

// ---------------- 下载任务 ----------------

func startDownload(req Obj, title string) *Job {
	j := newJob(orDefault(title, "匹配歌词"), "download")
	albumIDs := parseStringList(req["album_ids"])
	ids := parseStringList(req["ids"])
	hadIDs := req["ids"] != nil
	dryRun := false
	if b, ok := req["dry_run"].(bool); ok {
		dryRun = b
	}
	// mode: missing（只补缺，默认）/ selected（缺的补，已有只覆盖 overwrite_ids）/
	// all（整张重下，仍默认保护 perfect/manual）。legacy overwrite=true 等价 all。
	mode := orDefault(str(req["mode"]), "missing")
	if b, _ := req["overwrite"].(bool); b {
		mode = "all"
	}
	if mode != "missing" && mode != "selected" && mode != "all" {
		mode = "missing"
	}
	overwriteIDs := parseStringList(req["overwrite_ids"])
	forceManual, _ := req["force_manual"].(bool)
	lyricOpt := lyricOptionsFromReq(req)
	return jm.submit(j, func(j *Job) {
		targets := ids
		scopeByAlbum := len(albumIDs) > 0
		if scopeByAlbum {
			targets = append([]string{}, idsInAlbums(albumIDs)...)
			if len(targets) == 0 {
				// 显式给了专辑却找不到曲目，必须报错；绝不能回退成全库缺歌词。
				j.SetStage("失败", "选中的专辑没有曲目，已停止，不会回退全库")
				j.SetSummary(Obj{"error": "album_ids 没有对应曲目", "album_ids": albumIDs})
				j.SetStatus("error")
				return
			}
		}
		if len(targets) == 0 && hadIDs {
			j.SetStage("失败", "勾选的曲目已经不在曲库，已停止，不会回退全库")
			j.SetSummary(Obj{"error": "ids 没有对应曲目"})
			j.SetStatus("error")
			return
		}
		if len(targets) == 0 {
			// 只有完全没给范围（既没有 album_ids 也没有 ids）时才允许全库缺歌词。
			for _, t := range trackList() {
				if str(t["lrc_path"]) == "" {
					targets = append(targets, str(t["id"]))
				}
			}
		}
		j.SetTotal(len(targets))
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		cfg["bi"] = lyricOpt.Bi
		backupDir := ""
		if cfgBool(cfg, "auto_backup") && !dryRun {
			backupDir = newBackupDir()
		}
		var downloaded, skipped, failed []interface{}
		// 下载循环同样把逐首写库改成末尾一次批量写；取消时先落盘再退出，
		// 避免已经写入的歌词文件在曲库里没有登记。
		pendingFresh := []Obj{}
		pendingBase := []Obj{}
		pendingDownloaded := []interface{}{}
		flushPending := func() {
			if len(pendingFresh) == 0 {
				return
			}
			if err := saveTrackBatch(pendingFresh, pendingBase); err != nil {
				j.Logf("error", fmt.Sprintf("下载结果：%d 首曲库保存失败：%s", len(pendingFresh), err.Error()))
				for _, item := range pendingDownloaded {
					row, _ := item.(Obj)
					failed = append(failed, Obj{"id": row["id"], "reason": "歌词已写入，但曲库保存失败"})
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
			j.SetSummary(Obj{"downloaded": downloaded, "skipped": skipped, "failed": failed,
				"dry_run": dryRun, "mode": mode, "cancelled": true})
			j.SetStatus("cancelled")
		}
		for i, id := range targets {
			if j.Cancelled() {
				cancel()
				return
			}
			rec := trackByID(id)
			if rec == nil {
				skipped = append(skipped, Obj{"id": id, "reason": "曲目不在曲库里"})
				j.Tick(i+1, id)
				continue
			}
			base := copyObj(rec)
			j.Tick(i+1, str(rec["name"]))
			if b, _ := rec["instrumental"].(bool); b {
				skipped = append(skipped, Obj{"id": id, "reason": "纯音乐"})
				continue
			}
			// 已有歌词默认一律保留：删除 app 数据重扫后，旧曲目记录会丢，
			// 但 .lrc 还在；即使平台专辑已映射到具体 song_id，也不能因此
			// 把用户已经修过的歌词再整批覆盖。
			if str(rec["lrc_path"]) != "" {
				if mode == "missing" {
					skipped = append(skipped, Obj{"id": id, "reason": "已有歌词"})
					continue
				}
				if mode == "selected" && !contains(overwriteIDs, id) {
					skipped = append(skipped, Obj{"id": id, "reason": "已有歌词，未勾选覆盖"})
					continue
				}
				if lyricLocked(rec) && !forceManual {
					skipped = append(skipped, Obj{"id": id, "reason": "已人工确认或标记，默认保留"})
					continue
				}
			}
			pr := chooseForTrack(rec, cfg, j.Logf)
			if pr == nil || pr.Text == "" {
				skipped = append(skipped, Obj{"id": id, "reason": "没有匹配够好的候选"})
				j.Logf("info", str(rec["name"])+"：没有匹配够好的候选")
				continue
			}
			path, lines, err := saveLyricWithOptions(rec, pr.Text, dryRun, backupDir, lyricOpt)
			if err != nil {
				failed = append(failed, Obj{"id": id, "reason": err.Error()})
				j.Logf("error", str(rec["name"])+"："+err.Error())
				continue
			}
			row := Obj{"id": id, "name": str(rec["name"]), "source": pr.Cand.Source,
				"score": pr.Score, "lines": lines, "text": pr.Text, "path": path}
			if !dryRun {
				rec["lrc_path"] = path
				rec["lrc_name"] = filepath.Base(path)
				fresh := recheckTrack(rec, path, cfg)
				applyLyricReview(fresh, pr)
				pendingFresh = append(pendingFresh, fresh)
				pendingBase = append(pendingBase, base)
				pendingDownloaded = append(pendingDownloaded, row)
			} else {
				downloaded = append(downloaded, row)
			}
			j.Logf("info", fmt.Sprintf("%s：%s 写入 %d 行（评分 %.0f，%s）", str(rec["name"]), pr.Cand.Source, lines, pr.Score, pr.How))
		}
		flushPending()
		j.SetSummary(Obj{"downloaded": downloaded, "skipped": skipped, "failed": failed, "dry_run": dryRun, "mode": mode})
		j.SetStage("完成", fmt.Sprintf("写入 %d 首，跳过 %d，失败 %d", len(downloaded), len(skipped), len(failed)))
		j.SetStatus("done")
	})
}

// ---------------- 联网核对 ----------------

// startResolve 把「自动匹配专辑」从同步接口改为后台任务。
// 原先 /api/albums/resolve 在单次 HTTP 请求里串行访问外部平台，专辑多时
// 必然超过飞牛网关/反代的超时（504），前端拿到的不是 JSON 而是网关错误页。
// 这里改为秒回任务 ID，长耗时操作放后台队列，前端轮询进度。
func startResolve(req Obj, title string) *Job {
	j := newJob(orDefault(title, "自动匹配专辑"), "resolve")
	ids := parseStringList(req["album_ids"])
	force, _ := req["force"].(bool)
	return jm.submit(j, func(j *Job) {
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		// SetTotal 必须放在 resolveAlbumsEx 之前，否则整个运行期间前端看到的 total=0，
		// jobPct(j) = progress/0 永远是 0%，进度条不显示百分比。
		j.SetTotal(len(ids))
		j.Tick(0, "准备匹配平台专辑…")
		matched, failed := resolveAlbumsEx(cfg, ids, force,
			func(done, total int) {
				j.Tick(done, fmt.Sprintf("正在匹配平台专辑（%d/%d）", done, total))
			},
			func() bool { return j.Cancelled() })
		j.Tick(len(ids), "")
		if j.Cancelled() {
			j.SetSummary(Obj{"matched": len(matched), "failed": len(failed), "cancelled": true})
			j.Logf("info", "任务已取消，已匹配的专辑已保存")
			j.SetStatus("cancelled")
			return
		}
		j.Logf("info", fmt.Sprintf("专辑匹配：成功 %d 张，未匹配 %d 张", len(matched), len(failed)))
		j.SetSummary(Obj{"matched": len(matched), "failed": len(failed),
			"items": matched, "failed_detail": failed})
		j.SetStatus("done")
	})
}

// startCandidates 把「单曲多源检索候选」从同步接口改为后台任务。
// 原先 /api/candidates 在一次请求里串行检索三个平台、再逐条拉歌词正文，
// 候选多时会被飞牛网关超时掐断（504）。任务化后接口秒回，网络请求绑定
// 任务 ctx，可取消、不占网关连接。
func startCandidates(req Obj, title string) *Job {
	j := newJob(orDefault(title, "检索歌词候选"), "candidates")
	return jm.submit(j, func(j *Job) {
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		res, err := candidatesPayload(cfg, req)
		if err != nil {
			j.SetStage("失败", err.Error())
			j.SetSummary(Obj{"error": err.Error()})
			j.Logf("error", err.Error())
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

// startArtistAliases 把「联网查询歌手别名」任务化：该查询对最多 300 位歌手
// 逐个访问网易云搜索、总预算 120 秒，在 HTTP 请求里同步跑必然被飞牛网关
// 判 504。改为后台任务后接口秒回，结果放 summary，取消可中断在途请求。
func startArtistAliases() *Job {
	j := newJob("联网查询歌手别名", "artist_aliases")
	return jm.submit(j, func(j *Job) {
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		j.SetStage("查询", "正在逐个查询网易云歌手别名…")
		res := suggestOnlineArtistAliasesWithCfg(cfg, j.Context())
		if j.Cancelled() {
			j.SetStatus("cancelled")
			return
		}
		j.SetTotal(int(numOr(res["requested"], 0)))
		j.Tick(int(numOr(res["checked"], 0)), "")
		j.SetSummary(res)
		j.SetStatus("done")
	})
}

// startAlbumVersions 把「专辑版本查询」任务化：albumVersionsPy 串行搜索多个
// 平台并拉专辑详情，平台慢时同样会触发网关 504。
func startAlbumVersions(req Obj, title string) *Job {
	j := newJob(orDefault(title, "查询专辑版本"), "album_versions")
	return jm.submit(j, func(j *Job) {
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		res := albumVersionsForAPI(cfg, str(req["album_id"]), str(req["album_name"]),
			str(req["artist"]), str(req["platforms"]))
		j.SetSummary(res)
		j.SetStatus("done")
	})
}

// startAlbumPreview 把「整张专辑下载预览」任务化：逐首检索平台歌词并生成
// 差异，曲目多时同步请求会超时。
func startAlbumPreview(req Obj, title string) *Job {
	j := newJob(orDefault(title, "生成整张专辑预览"), "album_preview")
	albumID := str(req["album_id"])
	forceAll, _ := req["force_all"].(bool)
	return jm.submit(j, func(j *Job) {
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()
		res, err := previewAlbumDownloadWithCfg(cfg, albumID, forceAll)
		if err != nil {
			j.SetStage("失败", err.Error())
			j.SetSummary(Obj{"error": err.Error()})
			j.Logf("error", err.Error())
			j.SetStatus("error")
			return
		}
		if n, ok := numOr(res["tracks"], 0), true; ok {
			j.SetTotal(int(n))
			j.Tick(int(n), "")
		}
		j.SetSummary(res)
		j.SetStatus("done")
	})
}

func startVerify(req Obj, title string) *Job {
	j := newJob(orDefault(title, "核对歌词内容"), "verify")
	albumIDs := parseStringList(req["album_ids"])
	ids := parseStringList(req["ids"])
	hadIDs := req["ids"] != nil
	return jm.submit(j, func(j *Job) {
		targets := ids
		scopeByAlbum := len(albumIDs) > 0
		if scopeByAlbum {
			targets = append([]string{}, idsInAlbums(albumIDs)...)
			if len(targets) == 0 {
				// 与下载一致：显式给了专辑却找不到曲目，直接报错，不回退全库。
				j.SetStage("失败", "选中的专辑没有曲目，已停止，不会回退全库")
				j.SetSummary(Obj{"error": "album_ids 没有对应曲目", "album_ids": albumIDs})
				j.SetStatus("error")
				return
			}
		}
		if len(targets) == 0 && hadIDs {
			j.SetStage("失败", "勾选的曲目已经不在曲库，已停止，不会回退全库")
			j.SetSummary(Obj{"error": "ids 没有对应曲目"})
			j.SetStatus("error")
			return
		}
		if len(targets) == 0 && !scopeByAlbum {
			for _, t := range trackList() {
				if str(t["lrc_path"]) != "" {
					targets = append(targets, str(t["id"]))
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
		skippedOld := 0
		skippedNoLRC := 0
		saveFailed := 0
		// 核对结论也只批量落盘一次；取消时先保存已经核对完的曲目。
		pending := []Obj{}
		pendingBase := []Obj{}
		flushPending := func() {
			if len(pending) == 0 {
				return
			}
			if err := saveTrackBatch(pending, pendingBase); err != nil {
				saveFailed += len(pending)
				j.Logf("error", fmt.Sprintf("核对结果：%d 首曲库保存失败：%s", len(pending), err.Error()))
			}
			pending = nil
			pendingBase = nil
		}
		cancel := func() {
			flushPending()
			j.SetSummary(Obj{"ok": good, "warn": warn, "wrong": wrong, "unknown": unknown,
				"this_run": good + warn + wrong + unknown, "count": wrong, "skipped": skippedOld,
				"skipped_count": skippedOld, "skipped_no_lrc": skippedNoLRC, "save_failed": saveFailed,
				"cancelled": true})
			j.SetStatus("cancelled")
		}
		for i, id := range targets {
			if j.Cancelled() {
				cancel()
				return
			}
			rec := trackByID(id)
			if rec == nil {
				j.Tick(i+1, id)
				continue
			}
			// 核对只处理有 .lrc 的曲目；没有歌词直接跳过，不产生 unknown 洪水。
			if str(rec["lrc_path"]) == "" {
				skippedNoLRC++
				j.Tick(i+1, str(rec["name"]))
				continue
			}
			// 纯音乐不参与联网核对（与 1.8.38 一致）
			if b, ok := rec["instrumental"].(bool); ok && b {
				j.Tick(i+1, str(rec["name"]))
				skippedOld++
				continue
			}
			// 增量：歌词没改、规则版本相同、上次已有结论 → 直接跳过
			if v, ok := rec["verify"].(Obj); ok && !full {
				st := str(v["status"])
				if sameSig(v["sig"], fileSig(str(rec["lrc_path"]))) && str(v["rules"]) == rulesVer &&
					(st == "ok" || st == "warn" || st == "wrong" || st == "unknown") {
					switch st {
					case "ok":
						good++
					case "warn":
						warn++
					case "wrong":
						wrong++
					default:
						unknown++
					}
					j.Tick(i+1, str(rec["name"]))
					skippedOld++
					continue
				}
			}
			j.Tick(i+1, str(rec["name"]))
			res := checkTrack(rec, cfg, 5, 2, 0.3, 0.55)
			if b, ok := res["instrumental"].(bool); ok && b {
				rec["instrumental"] = true
				if str(rec["instrumental_by"]) == "" {
					rec["instrumental_by"] = "平台占位歌词"
				}
			}
			status := str(res["status"])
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
			detail := str(res["detail"])
			base := copyObj(rec)
			dropIssue(rec, "lrc_wrong")
			if status == "wrong" {
				addIssue(rec, "lrc_wrong", "high", detail, "replace_lyric",
					Obj{"reason": "content", "sim": mathRound(numOr(res["sim"], 0), 3),
						"source": str(res["source"])})
			} else if status == "warn" {
				addIssue(rec, "lrc_wrong", "medium", detail, "replace_lyric",
					Obj{"reason": "content", "sim": mathRound(numOr(res["sim"], 0), 3),
						"source": str(res["source"])})
			} else {
				recomputeStatus(rec)
			}
			rec["verify"] = Obj{"status": status, "sim": mathRound(numOr(res["sim"], 0), 3),
				"source": str(res["source"]), "detail": detail, "at": time.Now().Unix(),
				"rules": rulesVer, "sig": fileSig(str(rec["lrc_path"]))}
			pending = append(pending, rec)
			pendingBase = append(pendingBase, base)
			if i%5 == 0 && detail != "" {
				j.Logf("info", str(rec["name"])+"："+detail)
			}
		}
		flushPending()
		j.SetSummary(Obj{"ok": good, "warn": warn, "wrong": wrong, "unknown": unknown,
			"this_run": good + warn + wrong + unknown, "count": wrong, "skipped": skippedOld,
			"skipped_count": skippedOld, "skipped_no_lrc": skippedNoLRC, "save_failed": saveFailed})
		j.SetStage("完成", fmt.Sprintf("相似 %d，偏低 %d，疑似错配 %d，未核对 %d，无歌词跳过 %d",
			good, warn, wrong, unknown, skippedNoLRC))
		j.SetStatus("done")
	})
}

func mathRound(v float64, n int) float64 { return core.MathRound(v, n) }

func lyricSimilarity(a, b string) float64 {
	la := lyricCompareLines(a)
	lb := lyricCompareLines(b)
	if len(la) == 0 {
		return 0
	}
	lb = matchScript(la, lb)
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

// lyricCompareLines 取可比对歌词行。
// 有 [mm:ss] 时间轴就按时间轴条目取正文；没有时间轴的纯文本歌词按行取。
// 本地是纯文本时，原来的 parseText 会返回 0 条，导致相似度恒为 0。
func lyricCompareLines(text string) []string {
	text = normalizeText(text)
	var out []string
	if p := parseText(text); len(p.Entries) > 0 {
		for _, e := range p.Entries {
			if l := normCompareLine(e.Text); l != "" {
				out = append(out, l)
			}
		}
		return out
	}
	for _, ln := range strings.Split(text, "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "[") || metaTagRe.MatchString(ln) {
			continue
		}
		if l := normCompareLine(ln); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// normCompareLine 去掉括号里的和声/注释，再走 normLine。
// 例如 "It's been so long (long)" 与 "It's been so long" 视为同一行。
func normCompareLine(text string) string {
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
	return normLine(b.String())
}

// matchScript 只保留与本地歌词同一书写系统的候选行。
// 平台给中英双语时，本地是英文就丢掉中文翻译行，避免行数差和相似度被翻译行带偏。
func matchScript(local, cand []string) []string {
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

func lyricLineCount(text string) int {
	return len(lyricCompareLines(text))
}

func mathMin(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

// ---------------- 全自动 ----------------

func startAuto(req Obj, title string) *Job {
	if !autoJobBusy.CompareAndSwap(false, true) {
		return nil
	}
	// 全自动和扫描共用重任务槽位。全自动可能重新扫描、批量写歌词/标签，
	// 不能与扫描或另一个全自动并行。
	if !scanJobBusy.CompareAndSwap(false, true) {
		autoJobBusy.Store(false)
		return nil
	}
	j := newJob(orDefault(title, "全自动整理"), "auto")
	j.holdsAutoSlot.Store(true)
	j.holdsScanSlot.Store(true)
	return jm.submit(j, func(j *Job) {
		// 与扫描槽位同理：正常完成/取消会提前释放槽位让自动刮削接上，
		// defer 不能再次无条件 Store(false)，否则会清掉后来任务持有的槽位。
		var slotsReleased atomic.Bool
		releaseSlots := func() {
			if slotsReleased.CompareAndSwap(false, true) {
				autoJobBusy.Store(false)
				scanJobBusy.Store(false)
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
		doTagFix := boolReq(req, "tag_fix", cfgBool(loadConfig(), "tag_write")) // 默认尊重全局 tag_write 设置；前端显式传 tag_fix 可覆盖
		doAlbumMatch := boolReq(req, "album_match", true)
		doInstrumental := boolReq(req, "instrumental", true)
		lyricOpt := lyricOptionsFromReq(req)
		cfg["bi"] = lyricOpt.Bi
		if _, ok := req["fill_meta"].(bool); !ok {
			lyricOpt.FillMeta = true
		}
		inScope := func(t Obj) bool {
			if len(albumIDs) > 0 && contains(albumIDs, str(t["album_id"])) {
				return true
			}
			if len(trackIDs) > 0 && contains(trackIDs, str(t["id"])) {
				return true
			}
			return len(albumIDs) == 0 && len(trackIDs) == 0
		}

		var source []Obj
		var snap Obj
		var scanStarted int64
		// 非预检模式在扫描/占位写入之后重新读取当前曲库，避免继续用进入任务时的
		// 旧快照做下载/修复判断：用户在本任务运行期间打的纯音乐、人工处理或
		// 新写入的歌词，必须立刻影响后续阶段，不能被旧快照覆盖。
		refreshSource := func() {
			if dryRun {
				return
			}
			fresh := trackList()
			if scoped {
				keep := make([]Obj, 0, len(fresh))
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
			j.SetSummary(Obj{
				"tracks": scopeTracks, "downloaded": got, "axis_downloaded": axisGot,
				"planned_download": plannedDownload, "fixed": fixed, "formatted": formatted,
				"instrumental": instrumentalDone, "album_resolved": albumResolved,
				"album_failed": albumFailed, "tagged": tagged, "covers": covers,
				"save_failed": saveFailed, "dry_run": dryRun, "cancelled": true,
			})
			releaseSlots()
			j.SetStatus("cancelled")
		}
		if scoped {
			// 选中范围不重扫全库：读取现有入库记录，后续阶段全部只作用于这个范围。
			j.SetStage("读取", "正在读取选中曲目…")
			for _, t := range trackList() {
				if inScope(t) {
					source = append(source, t)
				}
			}
			if j.Cancelled() {
				setAutoCancelled()
				return
			}
			if len(source) == 0 {
				j.SetStage("失败", "选中的曲目没有入库记录，已停止，不会回退全库")
				j.SetSummary(Obj{"error": "album_ids/ids 没有对应曲目", "album_ids": albumIDs, "ids": trackIDs})
				j.SetStatus("error")
				return
			}
			snap = Obj{}
		} else {
			j.SetStage("扫描", "正在扫描曲库…")
			scanStarted = time.Now().Unix()
			scanCfg := cloneObj(cfg)
			scanCfg["bi"] = lyricOpt.Bi
			if dryRun {
				scanCfg["write_instrumental_lrc"] = false
			}
			res := scanLibrary(scanCfg, dbSnapshot(), full, func(i, total int, msg string) {
				if total > 0 {
					j.Tick(i*30/total, msg)
				}
			}, j.Cancelled)
			// 取消或目录不可访问时结果残缺，绝不能写库，否则会用半份/空结果
			// 覆盖整库，丢掉未扫描曲目与人工标记。
			if j.Cancelled() || res.Stopped {
				j.Logf("warn", "扫描已取消，曲库未改动，自动整理停止")
				setAutoCancelled()
				return
			}
			if len(res.BadRoots) > 0 {
				j.Logf("error", "以下音乐目录不可访问，自动整理已停止，曲库未改动："+strings.Join(res.BadRoots, "；"))
				j.SetSummary(Obj{"error": "音乐目录不可访问，曲库未改动", "bad_roots": res.BadRoots})
				j.SetStatus("error")
				return
			}
			source = res.Tracks
			db := Obj{"tracks": Obj{}, "stats": res.Stats, "orphans": res.Orphans, "updated": time.Now().Unix()}
			tmap := Obj{}
			for _, t := range res.Tracks {
				tmap[str(t["id"])] = t
			}
			// 与 startScan 一致：自动刮削基线跨扫描保留，否则每次全自动整理
			// 都会把整库当成「新增」重新处理，重试计数也被清零。
			prevTracks := dbTracks(dbSnapshot())
			for id, tv := range tmap {
				t, _ := tv.(Obj)
				old, _ := prevTracks[id].(Obj)
				if t == nil || old == nil {
					continue
				}
				for _, k := range []string{"auto_sig", "auto_at", "auto_try", "auto_try_sig"} {
					if v, ok := old[k]; ok {
						t[k] = v
					}
				}
			}
			// 空扫描保护（同 startScan）：0 首但原库有曲目时绝不写库。
			if emptyScanBlocked(len(tmap), len(prevTracks)) {
				j.Logf("warn", fmt.Sprintf("本次扫描 0 首，但原曲库有 %d 首；已停止，曲库未改动。请检查音乐目录、排除规则或存储池挂载", len(prevTracks)))
				j.SetSummary(Obj{"error": "空扫描保护：曲库未改动", "found": 0, "previous": len(prevTracks)})
				j.SetStatus("error")
				return
			}
			db["tracks"] = tmap
			snapAlbums := dbSnapshot()
			m, _ := snapAlbums["albums"].(Obj)
			if len(m) == 0 {
				if legacy, ok := snapAlbums["album_meta"].(Obj); ok && len(legacy) > 0 {
					m = legacy
				}
			}
			if m == nil {
				m = Obj{}
			}
			db["albums"] = m
			if !dryRun {
				if j.Cancelled() {
					setAutoCancelled()
					return
				}
				mergeFiles, prefetched := lrcPathExists(dbSnapshot(), db, j.Cancelled)
				if !prefetched {
					setAutoCancelled()
					return
				}
				if j.Cancelled() {
					setAutoCancelled()
					return
				}
				if err := store.ReplaceDBWithMerge(db, func(cur, next Obj) {
					mergeScanWithCurrentFiles(cur, next, scanStarted, mergeFiles)
				}); err != nil {
					j.Logf("error", "写入曲库失败，自动整理停止："+err.Error())
					j.SetStatus("error")
					return
				}
				libraryCache.Reset()
			}
			snap = db
		}

		// 专辑级匹配：自动流程自己先做；失败不影响后续逐首兜底。
		if doAlbumMatch {
			if dryRun {
				j.Logf("info", "预检模式：跳过专辑匹配请求（不改专辑元数据）")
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
					items, failed := resolveAlbums(cfg, ids, false)
					if j.Cancelled() {
						setAutoCancelled()
						return
					}
					albumResolved, albumFailed = len(items), len(failed)
					j.Logf("info", fmt.Sprintf("专辑匹配：成功 %d 张，未匹配 %d 张；未匹配后续按单曲逐首匹配。",
						albumResolved, albumFailed))
				}
			}
		}

		tmap := Obj{}
		for _, t := range source {
			tmap[str(t["id"])] = t
		}
		getRec := func(id string) Obj {
			if !dryRun {
				// 非预检模式只读当前曲库。改名/换路径后不能再用进入任务时的旧的
				// tmap，否则后续「统一格式」「标签」会按旧 ID/旧路径操作。
				return trackByID(id)
			}
			if t, ok := tmap[id].(Obj); ok {
				return t
			}
			return nil
		}

		// 纯音乐：按名称识别后统一写占位歌词（预检不写）。
		refreshSource()
		if doInstrumental {
			j.SetStage("纯音乐", "正在处理纯音乐占位歌词…")
			pendingInst := []Obj{}
			pendingInstBase := []Obj{}
			for _, t := range source {
				if j.Cancelled() {
					break
				}
				if !inScope(t) {
					continue
				}
				if b, _ := t["instrumental"].(bool); b && str(t["lrc_path"]) == "" {
					if dryRun {
						instrumentalDone++
						j.Logf("info", str(t["name"])+"：预检可写纯音乐占位歌词")
						continue
					}
					rec := getRec(str(t["id"]))
					if rec == nil {
						continue
					}
					// 任务运行期间人工改了标记或已经补了歌词，按当前记录为准。
					if b, _ := rec["instrumental"].(bool); !b || str(rec["lrc_path"]) != "" {
						continue
					}
					base := copyObj(rec)
					if p := writePlaceholder(rec); p != "" {
						rec["lrc_path"] = p
						rec["lrc_name"] = lrcNameOf(p)
						pendingInst = append(pendingInst, rec)
						pendingInstBase = append(pendingInstBase, base)
						j.Logf("info", str(rec["name"])+"：已写纯音乐占位歌词")
					} else {
						j.Logf("warn", str(rec["name"])+"：纯音乐占位歌词写入失败（目录可能无写权限）")
					}
				}
			}
			if len(pendingInst) > 0 {
				if err := saveTrackBatch(pendingInst, pendingInstBase); err != nil {
					saveFailed += len(pendingInst)
					j.Logf("error", fmt.Sprintf("纯音乐占位：%d 首曲库保存失败：%s", len(pendingInst), err.Error()))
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
				if str(t["lrc_path"]) == "" {
					downloads = append(downloads, str(t["id"]))
					continue
				}
				if !lyricLocked(t) && localTimelineMissing(t) {
					downloads = append(downloads, str(t["id"]))
				}
			}
		}
		backupDir := ""
		if !dryRun && cfgBool(cfg, "auto_backup") {
			backupDir = newBackupDir()
		}
		if doDownload {
			j.SetStage("下载", fmt.Sprintf("正在匹配 %d 首歌词…", len(downloads)))
			pendingDl := []Obj{}
			pendingDlBase := []Obj{}
			pendingGot, pendingAxis := 0, 0
			flushDl := func() {
				if len(pendingDl) == 0 {
					return
				}
				if err := saveTrackBatch(pendingDl, pendingDlBase); err != nil {
					saveFailed += len(pendingDl)
					j.Logf("error", fmt.Sprintf("自动补歌词：%d 首曲库保存失败：%s", len(pendingDl), err.Error()))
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
				if lyricLocked(rec) {
					continue
				}
				if str(rec["lrc_path"]) != "" && !localTimelineMissing(rec) {
					continue
				}
				base := copyObj(rec)
				j.Tick(30+i*30/maxInt(1, len(downloads)), str(rec["name"]))
				pr := chooseForTrack(rec, cfg, j.Logf)
				if pr == nil || pr.Text == "" {
					continue
				}
				parsed := parseText(normalizeText(pr.Text))
				if !parsed.HasTimeline || len(parsed.Entries) == 0 {
					j.Logf("warn", str(rec["name"])+"：平台候选没有时间轴，跳过")
					continue
				}
				hadLrc := str(rec["lrc_path"]) != ""
				if dryRun {
					plannedDownload++
					if hadLrc {
						j.Logf("info", fmt.Sprintf("%s：预检可补时间轴（%s，%s），未写入", str(rec["name"]), pr.Cand.Source, pr.How))
					} else {
						j.Logf("info", fmt.Sprintf("%s：预检可补歌词（%s，%s），未写入", str(rec["name"]), pr.Cand.Source, pr.How))
					}
					continue
				}
				if _, lines, err := saveLyricWithOptions(rec, pr.Text, false, backupDir, lyricOpt); err == nil {
					lrcPath := str(rec["lrc_path"])
					if lrcPath == "" {
						lrcPath = strings.TrimSuffix(str(rec["path"]), filepath.Ext(str(rec["path"]))) + ".lrc"
					}
					rec["lrc_path"] = lrcPath
					rec["lrc_name"] = filepath.Base(lrcPath)
					fresh := recheckTrack(rec, lrcPath, cfg)
					applyLyricReview(fresh, pr)
					pendingDl = append(pendingDl, fresh)
					pendingDlBase = append(pendingDlBase, base)
					pendingGot++
					if hadLrc {
						pendingAxis++
					}
					action := "补歌词"
					if hadLrc {
						action = "补时间轴"
					}
					j.Logf("info", fmt.Sprintf("%s：%s写入 %d 行（%s，%s）", str(rec["name"]), action, lines, pr.Cand.Source, pr.How))
				} else {
					j.Logf("warn", fmt.Sprintf("%s：%s", str(rec["name"]), err.Error()))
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
			fixSource := trackList()
			if dryRun {
				fixSource = source
			}
			if scoped {
				var keep []Obj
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
					fixTargets = append(fixTargets, str(t["id"]))
				}
			}
			pendingFix := []Obj{}
			pendingFixBase := []Obj{}
			flushFix := func() {
				if len(pendingFix) == 0 {
					return
				}
				if err := saveTrackBatch(pendingFix, pendingFixBase); err != nil {
					saveFailed += len(pendingFix)
					j.Logf("error", fmt.Sprintf("自动修复：%d 首曲库保存失败：%s", len(pendingFix), err.Error()))
				} else {
					fixed += len(pendingFix)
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
				base := copyObj(rec)
				j.Tick(60+i*10/maxInt(1, len(fixTargets)), str(rec["name"]))
				var issueForAction = func(a string) Obj {
					for _, is := range issueList(rec) {
						if str(is["fix"]) == a {
							return is
						}
					}
					return Obj{}
				}
				acts := []string{}
				for _, is := range issueList(rec) {
					fix := str(is["fix"])
					if fix == "" || fix == "download_lyric" {
						continue
					}
					if b, _ := is["manual"].(bool); b {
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
					if _, ok := actionLabels[a]; !ok {
						continue
					}
					msg, err := runActionWithOptions(rec, a, issueForAction(a), dryRun, backupDir, lyricOpt)
					if err != nil {
						j.Logf("warn", fmt.Sprintf("%s · %s：%s", str(rec["name"]), actionLabels[a], err.Error()))
						continue
					}
					details = append(details, msg)
				}
				if len(details) > 0 {
					j.Logf("info", str(rec["name"])+"："+strings.Join(details, "；"))
					if !dryRun {
						fresh := recheckTrack(rec, str(rec["lrc_path"]), cfg)
						applyManual(fresh, manualOf(rec), nil)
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
				// 修复阶段可能改名/换路径；统一格式必须基于最新曲库与最新路径，
				// 不能继续用进入修复前的旧 trackList 快照。
				fixSource = trackList()
				if scoped {
					var keep []Obj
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
			pendingFmt := []Obj{}
			pendingFmtBase := []Obj{}
			flushFmt := func() {
				if len(pendingFmt) == 0 {
					return
				}
				if err := saveTrackBatch(pendingFmt, pendingFmtBase); err != nil {
					saveFailed += len(pendingFmt)
					j.Logf("error", fmt.Sprintf("格式统一：%d 首曲库保存失败：%s", len(pendingFmt), err.Error()))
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
				rec := getRec(str(t["id"]))
				if rec == nil || str(rec["lrc_path"]) == "" || lyricLocked(rec) {
					continue
				}
				if b, _ := rec["instrumental"].(bool); b {
					continue
				}
				base := copyObj(rec)
				j.Tick(70+i*10/maxInt(1, len(fixSource)), str(rec["name"]))
				changed, err := finalizeLocalLyric(rec, lyricOpt, dryRun, backupDir)
				if err != nil {
					j.Logf("warn", str(rec["name"])+" · 统一格式："+err.Error())
					continue
				}
				if changed {
					suffix := ""
					if dryRun {
						suffix = "（预检）"
					}
					j.Logf("info", str(rec["name"])+"：已按简繁/中英/抬头设置统一"+suffix)
					if !dryRun {
						fresh := recheckTrack(rec, str(rec["lrc_path"]), cfg)
						applyManual(fresh, manualOf(rec), nil)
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
			var tagSource []Obj
			if dryRun {
				tagSource = source
			} else {
				tagSource = trackList()
				if scoped {
					var keep []Obj
					for _, t := range tagSource {
						if inScope(t) {
							keep = append(keep, t)
						}
					}
					tagSource = keep
				}
			}
			tagged, covers, tagSaveFailed, tagCancelled = scrapeAudioTagsFor(j, cfg, tagSource, inScope, getRec, dryRun, backupDir)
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
		j.SetSummary(Obj{"tracks": scopeTracks, "downloaded": got, "axis_downloaded": axisGot,
			"planned_download": plannedDownload, "fixed": fixed, "formatted": formatted,
			"instrumental": instrumentalDone, "album_resolved": albumResolved, "album_failed": albumFailed,
			"tagged": tagged, "covers": covers, "save_failed": saveFailed,
			"stats": snap["stats"], "dry_run": dryRun, "tag_fix": doTagFix,
			"zh": lyricOpt.Zh, "bi": lyricOpt.Bi, "album_match": doAlbumMatch, "scope": scopeLabel})
		msg := fmt.Sprintf("%s 共 %d 首，新补歌词 %d 首（其中补时间轴 %d 首），本地修复 %d 首，格式统一 %d 首，标签 %d 首 / 封面 %d 首",
			scopeLabel, scopeTracks, got, axisGot, fixed, formatted, tagged, covers)
		if saveFailed > 0 {
			msg += fmt.Sprintf("，曲库保存失败 %d 首", saveFailed)
		}
		if dryRun {
			msg = fmt.Sprintf("%s 共 %d 首，预检可补歌词 %d 首，可本地修复 %d 首，可统一格式 %d 首（未写入任何文件）",
				scopeLabel, scopeTracks, plannedDownload, fixed, formatted)
		}
		j.SetStage("完成", msg)
		releaseSlots()
		j.SetStatus("done")
	})
}

func boolReq(req Obj, key string, def bool) bool {
	if b, ok := req[key].(bool); ok {
		return b
	}
	return def
}

func uniqueAlbumIDs(tracks []Obj) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range tracks {
		id := str(t["album_id"])
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// localTimelineMissing 判断已有 .lrc 是否真的没有可用时间轴。
func localTimelineMissing(t Obj) bool {
	p := str(t["lrc_path"])
	if p == "" {
		return true
	}
	text, _, err := readLrcText(p)
	if err != nil {
		return false
	}
	parsed := parseText(normalizeText(text))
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

func hasLocalActions(t Obj, cfg Obj) bool {
	renameOn, _ := cfg["rename_audio_with_lrc"].(bool)
	for _, is := range issueList(t) {
		fix := str(is["fix"])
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

func startQuickFix(req Obj) *Job {
	codes := parseStringList(req["codes"])
	if c := str(req["code"]); c != "" && len(codes) == 0 {
		codes = []string{c}
	}
	var ids []string
	albumIDs := parseStringList(req["album_ids"])
	artistIDs := parseStringList(req["artist_ids"])
	explicit := parseStringList(req["ids"]) // 曲目列表中勾选后一键修复：只动这些曲目
	if len(explicit) == 0 && len(albumIDs) == 0 && len(artistIDs) == 0 {
		j := newJob("批量修复", "fix")
		return jm.submit(j, func(j *Job) {
			j.SetStatus("error")
			j.Logf("error", "没有指定曲目、专辑或歌手范围，已拒绝全库修复")
		})
	}
	for _, t := range trackList() {
		if len(explicit) > 0 && !contains(explicit, str(t["id"])) {
			continue
		}
		if len(albumIDs) > 0 && !contains(albumIDs, str(t["album_id"])) {
			continue
		}
		if len(artistIDs) > 0 && !contains(artistIDs, str(t["artist_id"])) {
			continue
		}
		for _, is := range issueList(t) {
			if contains(codes, str(is["code"])) || len(codes) == 0 {
				ids = append(ids, str(t["id"]))
				break
			}
		}
	}
	if len(ids) == 0 {
		j := newJob("批量修复", "fix")
		return jm.submit(j, func(j *Job) {
			j.SetStatus("error")
			j.Logf("error", "所选范围内没有匹配的问题，未执行修复（不会回退到全库）")
		})
	}
	req2 := Obj{"ids": ids, "dry_run": false}
	acts := []string{}
	for _, c := range codes {
		if a := codeActions[c]; a != "" && !contains(acts, a) {
			acts = append(acts, a)
		}
	}
	if len(acts) > 0 {
		req2["actions"] = acts // 菜单里的「双语修复」只做双语整理，不再顺带修其它问题
	} else if len(codes) > 0 {
		j := newJob("批量修复", "fix")
		return jm.submit(j, func(j *Job) {
			j.SetStatus("error")
			j.Logf("error", "所选问题类型没有对应的自动修复动作，已拒绝全库修复")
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
	return startFix(req2, "批量修复")
}
