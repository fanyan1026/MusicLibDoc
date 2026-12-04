package jobs

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 增量扫描必须与手动/自动扫描共用 ScanJobBusy：整库扫描结束时会用「扫描
// 开始时」的快照做 ReplaceDBWithMerge，若增量写库与它并发，扫描期间新增的
// 曲目不在其 next 里，会被整库替换直接抹掉。所以这里不再单开槽位，而是和
// StartScan 一样抢 ScanJobBusy；抢不到就不排队，由 watch.go 的防抖重试。

// StartWatchScan 把一个（或一批）变化目录纳入增量扫描。dirs 为空表示全库
// （inotify 溢出兜底）。任务复用 Default 队列，并占用重任务槽位。
func StartWatchScan(dirs []string) *Job {
	if !ScanJobBusy.CompareAndSwap(false, true) {
		// 手动扫描/全自动正在占用槽位：不排队，由 watch.go 防抖重试。
		return nil
	}
	title := "实时监控 · 增量扫描"
	j := NewJob(title, "watchscan")
	j.HoldsScanSlot.Store(true)
	return Default.Submit(j, func(j *Job) {
		// 幂等释放：写库完成后必须先放开槽位，trigger 里的 StartAuto 才抢得到。
		// 取消队列任务时 ReleaseQueuedSlots 也会释放，故这里必须幂等。
		var slotReleased atomic.Bool
		releaseSlot := func() {
			if slotReleased.CompareAndSwap(false, true) {
				j.ReleaseQueuedSlots()
			}
		}
		defer releaseSlot()
		cfg, doneCfg := jobConfig(j)
		defer doneCfg()

		snap := dbSnapshot()
		prevTracks := store.DbTracks(snap)

		// 过滤掉已被排除/不在配置内的目录，并去掉父子重复（父目录已覆盖子目录）。
		roots := NormalizeWatchRoots(cfg, dirs)
		if len(roots) == 0 {
			j.Logf("warn", "没有需要扫描的变化目录")
			j.SetStatus("done")
			return
		}
		j.SetStage("检测", fmt.Sprintf("增量扫描 %d 个变化目录", len(roots)))
		j.Logf("info", "实时监控触发："+strings.Join(shortPaths(roots, 3), "；"))

		res := scan.ScanLibraryIn(cfg, snap, false, roots, func(i, total int, msg string) {
			if total > 0 {
				j.SetTotal(total)
			}
			j.Tick(i, msg)
		}, j.Cancelled)
		if j.Cancelled() || res.Stopped {
			j.Logf("warn", "增量扫描已取消，曲库未改动")
			j.SetStatus("cancelled")
			return
		}
		// 单个目录暂时不可访问（挂载抖动）不是致命错误：只记录并跳过该目录，
		// 不整库替换，也不删除它的曲目（用户可点「立即检查」人工兜底）。
		if len(res.BadRoots) > 0 {
			j.Logf("warn", "部分目录不可访问，已跳过："+strings.Join(res.BadRoots, "；"))
		}
		// 不可访问的目录不能参与删除判定：挂载抖动时该目录下所有曲目都会因为
		// 「本次扫描结果里不存在」而被误删。只在安全的根目录范围内删曲目。
		removalRoots := WatchRemovalRoots(roots, res.BadRoots)

		// 生成变化记录：保留自动刮削基线与人工字段，和完整扫描口径一致。
		tmap := map[string]core.Obj{}
		for _, t := range res.Tracks {
			id := core.Str(t["id"])
			old, _ := prevTracks[id].(core.Obj)
			if old != nil {
				for _, k := range []string{"auto_sig", "auto_at", "auto_try", "auto_try_sig"} {
					if v, ok := old[k]; ok {
						t[k] = v
					}
				}
			}
			tmap[id] = t
		}

		// 计算需要移除的曲目：只删除「路径落在本次扫描根目录内、但扫描结果里
		// 已经不存在」的曲目。绝不因为一次局部扫描就删除库外或其它目录的曲目。
		var removeIDs []string
		for id, tv := range prevTracks {
			t, _ := tv.(core.Obj)
			if t == nil {
				continue
			}
			if _, still := tmap[id]; still {
				continue
			}
			if InAnyRoot(core.Str(t["path"]), removalRoots) {
				removeIDs = append(removeIDs, id)
			}
		}

		orphans := MergeWatchOrphans(parseStringList(snap["orphans"]), res.Orphans, removalRoots)
		// 曲目和孤立歌词必须在同一次写库中更新，否则新增/删除/配对 LRC 后，
		// 页面会长期保留上次全库扫描时的 orphan 状态。
		if err := store.DbWrite(func(db core.Obj) {
			ApplyWatchScanTracks(store.DbTracks(db), prevTracks, tmap, removeIDs)
			db["orphans"] = orphans
		}); err != nil {
			j.Logf("error", "增量写入曲库失败："+err.Error())
			j.SetStatus("error")
			return
		}
		scan.LibraryCache.Reset()
		scan.CoverClear()
		j.Tick(len(tmap), "完成")
		j.SetStage("完成", fmt.Sprintf("更新 %d 首，移除 %d 首", len(tmap), len(removeIDs)))
		j.SetSummary(core.Obj{
			"tracks": len(tmap), "removed": len(removeIDs), "dirs": len(roots), "watch": true,
		})
		j.SetStatus("done")

		// 必须先释放扫描槽位，否则 trigger 里的 StartAuto 抢不到同一个槽位。
		releaseSlot()
		// 变化曲目写库后立刻触发自动刮削（若开启）：只处理本次新增/变更且仍
		// 有问题的曲目，复用现有 StartAuto 链路，不再等人工补漏。
		triggerWatchAutoScrape(tmap)
	})
}

func ApplyWatchScanTracks(tracks, prevTracks core.Obj, next map[string]core.Obj, removeIDs []string) {
	for id, rec := range next {
		base, _ := prevTracks[id].(core.Obj)
		cur, _ := tracks[id].(core.Obj)
		// 扫描使用的是开始时的快照；提交时必须以锁内最新值合并，避免覆盖
		// 扫描期间完成的人工标记、歌词下载或核对结果。
		tracks[id] = MergeTrackSave(base, rec, cur)
	}
	for _, id := range removeIDs {
		delete(tracks, id)
	}
}

// NormalizeWatchRoots 过滤并去重变化目录；dirs 为空返回配置里的全部音乐目录。
func MergeWatchOrphans(current, scanned []string, scannedRoots []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(current)+len(scanned))
	for _, p := range current {
		if InAnyRoot(p, scannedRoots) || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	for _, p := range scanned {
		if !InAnyRoot(p, scannedRoots) || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func NormalizeWatchRoots(cfg core.Obj, dirs []string) []string {
	configured := store.MusicDirs(cfg)
	if len(dirs) == 0 {
		return configured
	}
	excludes := store.ExcludeDirs(cfg)
	valid := map[string]bool{}
	for _, d := range configured {
		valid[filepath.Clean(d)] = true
	}
	out := []string{}
	seen := map[string]bool{}
	for _, d := range dirs {
		d = filepath.Clean(d)
		if !valid[d] && !store.SafeInside(d, configured) {
			continue
		}
		if excludes[filepath.Base(d)] {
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
	return compact
}

func InAnyRoot(path string, roots []string) bool {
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

// WatchRemovalRoots 从删除判定范围里剔除本次不可访问的目录。
// 只传路径完全相等的项：BadRoots 来自 roots 本身，不是任意子串。
func WatchRemovalRoots(roots, badRoots []string) []string {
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

// triggerWatchAutoScrape 从本次扫描结果里挑出「 sig 变了、且仍有问题」的
// 曲目，交给现有 StartAuto 刮削。用 CAS 抢 AutoScrapeBusy，抢不到就跳过
// （后续事件会覆盖），保证同一时刻只有一个自动刮削任务。
func triggerWatchAutoScrape(tmap map[string]core.Obj) {
	cfg := store.LoadConfig()
	a, _ := cfg["auto_scrape"].(core.Obj)
	if a == nil || !core.Truthy(a["enabled"]) {
		return
	}
	if !AutoScrapeBusy.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer AutoScrapeBusy.Store(false)
		ids := []string{}
		for id, t := range tmap {
			if t == nil {
				continue
			}
			sig := core.Str(t["sig"])
			seen := core.Str(t["auto_sig"])
			if seen == sig && seen != "" {
				continue
			}
			if AutoNeedsAction(t) {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			return
		}
		batch := int(core.NumOr(a["max_batch"], 200))
		if batch < 1 {
			batch = 1
		}
		if len(ids) > batch {
			ids = ids[:batch]
		}
		title := fmt.Sprintf("自动刮削（实时监控 %d 首）", len(ids))
		autoJob := StartAuto(core.Obj{
			"ids": ids, "download": true, "local_fix": true,
			"album_match": true, "instrumental": true,
			"tag_fix": store.CfgBool(cfg, "tag_write"), "fill_meta": true, "title": title,
		}, title)
		if autoJob == nil {
			return
		}
		if !waitJob(autoJob, 3*time.Hour) {
			SetAutoScrapeState("error", "实时监控刮削超过 3 小时没有完成，已终止")
			return
		}
		st := autoJob.GetStatus()
		if st == "done" {
			if err := MarkAutoResult(CompletedAutoIDs(autoJob, ids)); err != nil {
				SetAutoScrapeState("error", "实时监控刮削结果保存失败："+err.Error())
				return
			}
			SetAutoScrapeState("done", "实时监控触发："+title)
		}
	}()
}
