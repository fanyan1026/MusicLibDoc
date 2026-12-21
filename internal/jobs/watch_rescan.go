package jobs

// 「已经自己搬过文件」的接口登记的补扫队列：接口不能直接起扫描任务，否则会和
// 实时会话重复扫，也会在测试里留下后台遍历、把临时目录清不干净。

import (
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
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

var (
	rescanMu       sync.Mutex
	rescanPending  = map[string]bool{}
	rescanLoopOnce sync.Once
)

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

// startRescanLoop 由 StartMusicWatcher 启动一次：把 RequestRescan 登记的目录
// 交给增量扫描；扫描槽位被占时放回队列，下一轮（5 秒后）再试。
func startRescanLoop(m *Manager) {
	rescanLoopOnce.Do(func() {
		go func() {
			t := time.NewTicker(5 * time.Second)
			defer t.Stop()
			for range t.C {
				// 单轮兜底：一次 panic 只该丢这一轮，循环必须活着，
				// 否则搬过文件的目录再也不会有增量补扫。
				func() {
					defer store.RecoverLog("重扫循环", nil)
					dirs := takeRescanDirs()
					if len(dirs) == 0 {
						return
					}
					if m.startWatchScan(dirs) == nil {
						requeueRescan(dirs)
					}
				}()
			}
		}()
	})
}

// mergeWatchScanTracks 在写锁内按当前曲库合并本次扫描到的曲目，不改动 tracks。
// 只返回真正需要落库的条目：和锁内当前值完全一致的曲目（绝大多数是签名未变、
// 原样复用的）不写，避免监听扫描一次事件就把整根曲目 upsert 一遍。
// 扫描内部字段 reused 必须先摘掉再比较/落库，与全库扫描 changeScanTracks 同口径。
func mergeWatchScanTracks(tracks, prevTracks core.Obj, next map[string]core.Obj) map[string]core.Obj {
	merged := make(map[string]core.Obj, len(next))
	for id, rec := range next {
		base, _ := prevTracks[id].(core.Obj)
		cur, _ := tracks[id].(core.Obj)
		// 扫描使用的是开始时的快照；提交时必须以锁内最新值合并，避免覆盖
		// 扫描期间完成的人工标记、歌词下载或核对结果。
		out := withoutScanMark(library.MergeTrackSave(base, rec, cur))
		if cur != nil && reflect.DeepEqual(cur, out) {
			continue
		}
		merged[id] = out
	}
	return merged
}

// mergeWatchScanTracksModels 是 mergeWatchScanTracks 的 typed 版本。
func mergeWatchScanTracksModels(cur, prev, next []model.Track) []model.Track {
	prevBy := trackIndex(prev)
	curBy := trackIndex(cur)
	merged := make([]model.Track, 0, len(next))
	for _, rec := range next {
		base := prevBy[rec.ID]
		c := curBy[rec.ID]
		out := withoutScanMark(library.MergeTrackSave(base.Obj(), rec.Obj(), c.Obj()))
		if c.ID != "" && reflect.DeepEqual(c.Obj(), out) {
			continue
		}
		merged = append(merged, model.TrackFromObj(out))
	}
	return merged
}

func recordIntakeOnScanModels(prevTracks, next []model.Track, carried map[string]string) {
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
			Size: int64(core.NumOr(t.Extra["size"], 0)), Status: intake.StatusScanned,
		})
	}
	if _, err := led.AddMany(pending); err != nil {
		Logf("WARN", "Failed to record scanned tracks in the intake ledger: "+err.Error())
	}
	advancePlacedIntakeModels(led, next)
}

func advancePlacedIntakeModels(led *intake.Ledger, tmap []model.Track) {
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
		Logf("WARN", "Failed to advance the intake ledger after scan: "+serr.Error())
	}
}

// intakesDonor 若该路径已有整理任务留下的记录就直接返回 true（不再重复记）；
// placed -> scanned 统一交给后面的 advancePlacedIntake 批量推进。

func triggerWatchAutoScrapeModels(tmap []model.Track) {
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
		defer store.RecoverLog("自动刮削", nil)
		ids := []string{}
		for _, t := range tmap {
			sig := core.Str(t.Extra["sig"])
			seen := core.Str(t.Extra["auto_sig"])
			if seen == sig && seen != "" {
				continue
			}
			if AutoNeedsActionTrack(t) {
				ids = append(ids, t.ID)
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
			"title_code": "watch_auto_scrape_job", "title_params": core.Obj{"n": len(ids)},
		}, title)
		if autoJob == nil {
			return
		}
		if !waitJob(autoJob, autoScrapeCycleWait) {
			msg := fmt.Sprintf("实时监控刮削超过 %d 小时没有完成，已终止", int(autoScrapeCycleWait/time.Hour))
			setAutoScrapeState("error", msg, autoStatePart("auto_watch_timeout", msg, core.Obj{"hours": int(autoScrapeCycleWait / time.Hour)}))
			return
		}
		st := autoJob.GetStatus()
		if st == "done" {
			if err := markAutoResult(completedAutoIDs(autoJob, ids)); err != nil {
				msg := "实时监控刮削结果保存失败：" + err.Error()
				setAutoScrapeState("error", msg, autoStatePart("auto_watch_result_save_failed", msg, nil))
				return
			}
		}
		setAutoScrapeState(st, "实时监控自动刮削完成", nil)
	}()
}

// watchDebounceOf 读配置里的防抖秒数并夹到 [min,max]。

func tracksFromAnyMap(tracks core.Obj) []model.Track {
	out := make([]model.Track, 0, len(tracks))
	for id, raw := range tracks {
		rec, ok := raw.(core.Obj)
		if !ok {
			continue
		}
		t := model.TrackFromObj(rec)
		if t.ID == "" {
			t.ID = id
		}
		out = append(out, t)
	}
	return out
}

// advancePlacedIntake 把账本里仍为 placed 的记录，按 dst 在曲库里存在与否推进状态。

func tracksFromObjMap(tracks map[string]core.Obj) []model.Track {
	out := make([]model.Track, 0, len(tracks))
	for id, rec := range tracks {
		t := model.TrackFromObj(rec)
		if t.ID == "" {
			t.ID = id
		}
		out = append(out, t)
	}
	return out
}
