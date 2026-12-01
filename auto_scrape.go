package main

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

var autoScrapeStarted = time.Now()
var autoScrapeBusy atomic.Bool

// startAutoScrapeScheduler 常驻在现有 Go 进程里：启动后延迟 2 分钟做第一次，
// 之后按配置间隔增量扫描。只处理新增/变更/仍然有问题的曲目，不重扫全库，
// 也不覆盖已有 .lrc；标签/封面只在用户显式打开"同时改音频标签"后由手动按钮触发。
func startAutoScrapeScheduler() {
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			cfg := loadConfig()
			a, _ := cfg["auto_scrape"].(Obj)
			if a == nil || !truthy(a["enabled"]) {
				continue
			}
			interval := int(numOr(a["interval_minutes"], 60))
			if interval < 5 {
				interval = 5
			}
			last := int64(numOr(a["last_run"], 0))
			due := autoScrapeStarted.Add(2 * time.Minute)
			if last > 0 {
				due = time.Unix(last, 0).Add(time.Duration(interval) * time.Minute)
			}
			if time.Now().Before(due) {
				continue
			}
			// check-then-set 会让调度器和 HTTP 同时看到 false 后各起一轮；
			// 用 CAS 抢锁，只有真正拿到 busy 的入口才能启动。
			if !autoScrapeBusy.CompareAndSwap(false, true) {
				continue
			}
			go func() {
				defer func() { autoScrapeBusy.Store(false) }()
				runAutoScrapeCycle()
			}()
		}
	}()
}

func runAutoScrapeCycle() {
	if jm.activeByKind("scan") != nil || jm.activeByKind("auto") != nil || jm.activeByKind("download") != nil {
		return
	}
	prev := dbSnapshot()
	scanJob := startScan(prev, false, "自动刮削 · 扫描", "std")
	if scanJob == nil {
		setAutoScrapeState("scan_busy", "已有扫描任务在进行，本轮跳过")
		return
	}
	waitJob(scanJob, 30*time.Minute)
	if scanJob.getStatus() != "done" {
		setAutoScrapeState("scan_error", "扫描失败："+str(scanJob.snapshot()["stage"]))
		return
	}
	cfg := loadConfig()
	a, _ := cfg["auto_scrape"].(Obj)
	batch := int(numOr(a["max_batch"], 200))
	if batch < 1 {
		batch = 1
	}
	if batch > 1000 {
		batch = 1000
	}

	now := dbSnapshot()
	tracks := dbTracks(now)
	var candidates []string
	var markNormal []string
	for id, tv := range tracks {
		t, _ := tv.(Obj)
		if t == nil {
			continue
		}
		sig := str(t["sig"])
		seen := str(t["auto_sig"])
		if seen == sig && seen != "" {
			continue
		}
		if seen == "" && !autoNeedsAction(t) {
			markNormal = append(markNormal, id)
			continue
		}
		candidates = append(candidates, id)
	}
	if len(candidates) > batch {
		candidates = candidates[:batch]
	}
	// 第一次开启时把本来正常的曲目记基线，避免下一轮把整库当"新增"再跑一遍。
	if len(markNormal) > 0 {
		markAutoSeen(markNormal)
	}
	if len(candidates) == 0 {
		setAutoScrapeState("none", "没有新增、变更或待处理曲目")
		return
	}

	title := fmt.Sprintf("自动刮削（%d 首）", len(candidates))
	autoJob := startAuto(Obj{
		"ids": candidates, "download": true, "local_fix": true,
		"album_match": true, "instrumental": true,
		// tag_fix 尊重全局设置 tag_write（默认 false）。用户在设置页开了就自动写 tag。
		"tag_fix":   cfgBool(loadConfig(), "tag_write"),
		"fill_meta": true, "title": title,
	}, title)
	if autoJob == nil {
		setAutoScrapeState("auto_busy", "已有全自动或扫描任务在进行，本轮跳过")
		return
	}
	waitJob(autoJob, 3*time.Hour)
	st := autoJob.getStatus()
	// 只有正常完成才记账：失败、取消或超时的半途结果绝不能写成 auto_sig，
	// 否则下一轮会以为这些曲目已处理完而永远不再重试。
	if st == "done" {
		markAutoResult(candidates)
	} else if st != "error" && st != "cancelled" {
		st = "error" // waitJob 超时（仍在 running）也按失败记账
	}
	s := ""
	// waitJob 超时时任务可能仍在 running；必须走快照读，不能直接读字段，
	// 否则与任务 goroutine 的 SetSummary/SetStage 构成 data race。
	view := autoJob.snapshot()
	if summary, _ := view["summary"].(Obj); summary != nil {
		s = str(summary["scope"]) + "；" + str(view["stage"])
	}
	setAutoScrapeState(st, s)
}

// markAutoResult 只把已经不再缺歌词/不再有问题的曲目记为完成；仍然有问题的曲目
// 最多重试 3 轮，之后停止自动重试，避免源站一直不可用时每小时空跑。
//
// auto_sig 与 auto_try_sig 职责分离：
//
//	auto_sig       ：scan 阶段用来判断"这个文件版本我是否已处理过（修好或放弃）"。
//	                 写了它 → scan 的 seen==sig 会跳过。只有修好或 try>=3 放弃时才写。
//	auto_try_sig   ：markAutoResult 内部用来锚定 try 累加。needsAction 时也要写，
//	                 否则下一轮 scan 进来后 markAutoResult 里 try 永远是 1 → 到不了 3。
//	                 文件被重写后 sig 变化 → auto_try_sig != sig → try 重置为 1，给新文件满额机会。
func markAutoResult(ids []string) {
	if len(ids) == 0 {
		return
	}
	dbWrite(func(db Obj) {
		tracks, _ := db["tracks"].(Obj)
		if tracks == nil {
			return
		}
		now := time.Now().Unix()
		for _, id := range ids {
			t, _ := tracks[id].(Obj)
			if t == nil {
				continue
			}
			sig := str(t["sig"])
			// try 累加：auto_try_sig 锚定"当前文件版本是否为同一个"。
			// 文件被重写后 sig 变化 → try 重置为 1，清掉上代遗留的 auto_sig，
			// 否则 scan 会把新文件当成上代已放弃的版本直接跳过。
			try := 1
			if str(t["auto_try_sig"]) == sig && sig != "" {
				try = int(numOr(t["auto_try"], 0)) + 1
			} else {
				t["auto_sig"] = ""
			}
			if !autoNeedsAction(t) {
				// 已修好：记录基线并清零重试次数，将来文件再变更时重新计数。
				t["auto_sig"] = sig
				t["auto_try_sig"] = ""
				t["auto_at"] = now
				t["auto_try"] = 0
				continue
			}
			// 还有问题：必须推进 try 计数 + 写 auto_try_sig，让下一轮 scan 进来时
			// markAutoResult 能正确判断"这是第 N 次重试"。不写 auto_sig（除非放弃），
			// 否则 scan 看到 seen==sig 会把还没真正处理完的版本给跳过。
			t["auto_try"] = try
			t["auto_try_sig"] = sig
			if try >= 3 {
				// 放弃：写 auto_sig = sig，让 scan 的 seen==sig 判断直接跳过，
				// 停止自动重试；文件签名变化后仍会重新进入队列。
				t["auto_sig"] = sig
				t["auto_at"] = now
			}
		}
	})
}

func autoNeedsAction(t Obj) bool {
	if b, _ := t["instrumental"].(bool); b {
		return false
	}
	if str(t["lrc_path"]) == "" && str(t["inline_key"]) == "" {
		return true
	}
	if str(t["status"]) != "ok" {
		return true
	}
	if len(asList(t["issues"])) > 0 {
		return true
	}
	return false
}

// markAutoSeen 只记录当前文件签名；写失败/没处理完的曲目在下一轮仍会因签名未变而保留。
func markAutoSeen(ids []string) {
	if len(ids) == 0 {
		return
	}
	dbWrite(func(db Obj) {
		tracks, _ := db["tracks"].(Obj)
		if tracks == nil {
			return
		}
		for _, id := range ids {
			t, _ := tracks[id].(Obj)
			if t == nil {
				continue
			}
			t["auto_sig"] = str(t["sig"])
			t["auto_at"] = time.Now().Unix()
		}
	})
}

func setAutoScrapeState(status, summary string) {
	// 后台 goroutine 与设置页 POST 可能并发写 config，必须走锁内读-改-写。
	_ = store.UpdateConfig(func(cfg Obj) error {
		a, _ := cfg["auto_scrape"].(Obj)
		if a == nil {
			a = Obj{}
		}
		a["last_run"] = time.Now().Unix()
		a["last_status"] = status
		if summary != "" {
			a["last_summary"] = summary
		}
		cfg["auto_scrape"] = a
		return nil
	})
	logf("INFO", "自动刮削："+status+" "+summary)
}

func waitJob(j *Job, timeout time.Duration) {
	if j == nil {
		return
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		switch j.getStatus() {
		case "done", "error", "cancelled":
			return
		}
		time.Sleep(2 * time.Second)
	}
}

func autoScrapeSnapshot() Obj {
	cfg := loadConfig()
	a, _ := cfg["auto_scrape"].(Obj)
	if a == nil {
		a = Obj{}
	}
	out := Obj{
		"enabled":          truthy(a["enabled"]),
		"interval_minutes": int(numOr(a["interval_minutes"], 60)),
		"max_batch":        int(numOr(a["max_batch"], 200)),
		"last_run":         int64(numOr(a["last_run"], 0)),
		"last_status":      str(a["last_status"]),
		"last_summary":     str(a["last_summary"]),
		"busy":             autoScrapeBusy.Load(),
	}
	return out
}

func truthy(v interface{}) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return strings.EqualFold(x, "true") || x == "1" || x == "on"
	case float64:
		return x != 0
	case int:
		return x != 0
	}
	return false
}
