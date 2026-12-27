// Package jobs 编排后台任务队列、扫描、刮削、修复与目录监听。
package jobs

import (
	"fmt"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

var AutoScrapeBusy atomic.Bool

// 自动刮削一轮的等待上限：扫描 30 分钟，后续自动任务 3 小时；
// waitJob 轮询从 2 秒指数退避到 30 秒，避免长任务把 CPU 唤醒打满。
const (
	autoScrapeScanWait     = 30 * time.Minute
	autoScrapeCycleWait    = 3 * time.Hour
	waitJobInitialInterval = 2 * time.Second
	waitJobMaxInterval     = 30 * time.Second
)

// RunAutoScrapeCycle 由「立即检查新增/变更」按钮触发，做一次全库增量扫描 +
// 刮削。常驻定时器已移除：日常变化由实时监控（fsnotify）事件驱动，事件
// 漏掉时（远程挂载/网盘无 inotify、队列溢出）由用户点此按钮人工补漏。
// 只处理新增/变更/仍然有问题的曲目，不覆盖已有 .lrc，不写音频标签。
func (m *Manager) RunAutoScrapeCycle() {
	if m.ActiveByKind("scan") != nil || m.ActiveByKind("auto") != nil || m.ActiveByKind("download") != nil {
		return
	}
	if !m.autoScrapePhaseScan() {
		return
	}
	// 同一轮只取一份配置快照：以前 batch 用扫描前的配置、tag_fix 用扫描后的最新
	// 配置，同一轮里两套语义。这里统一用这份，改动要等下一轮才生效。
	cfg := store.LoadConfig()
	batch := autoScrapeBatchSize(cfg)
	candidates, ok := autoScrapeCandidates(batch)
	if !ok {
		return
	}
	autoJob := m.autoScrapeStart(cfg, candidates)
	if autoJob == nil {
		return
	}
	if !waitJobWithManager(m, autoJob, autoScrapeCycleWait) {
		msg := fmt.Sprintf("全自动整理超过 %d 小时没有完成，已终止", int(autoScrapeCycleWait/time.Hour))
		setAutoScrapeState("auto_error", msg, autoStatePart("auto_cycle_timeout", msg, model.NoteParams{"hours": int(autoScrapeCycleWait / time.Hour)}))
		return
	}
	autoScrapeReport(autoJob, candidates)
}

// autoScrapePhaseScan 起一轮增量扫描并等它结束；返回 false 表示本轮跳过。
func (m *Manager) autoScrapePhaseScan() bool {
	scanJob := m.StartScan(false, "自动刮削 · 扫描", "std")
	if scanJob == nil {
		msg := "已有扫描任务在进行，本轮跳过"
		setAutoScrapeState("scan_busy", msg, autoStatePart("auto_scan_busy", msg, nil))
		return false
	}
	if !waitJobWithManager(m, scanJob, autoScrapeScanWait) {
		msg := fmt.Sprintf("扫描超过 %d 分钟没有完成，已终止", int(autoScrapeScanWait/time.Minute))
		setAutoScrapeState("scan_error", msg, autoStatePart("auto_scan_timeout", msg, model.NoteParams{"minutes": int(autoScrapeScanWait / time.Minute)}))
		return false
	}
	return true
}

// autoScrapeBatchSize 取本轮批量上限：1..1000，默认 200。
func autoScrapeBatchSize(cfg map[string]any) int {
	a, _ := cfg["auto_scrape"].(map[string]any)
	batch := int(core.NumOr(a["max_batch"], 200))
	if batch < 1 {
		batch = 1
	}
	if batch > 1000 {
		batch = 1000
	}
	return batch
}

// autoScrapeCandidates 挑出本轮要跑自动刮削的曲目，并落「只需记基线」的签名。
// 返回 false 表示本轮到此为止（基线保存失败或没有候选）。
func autoScrapeCandidates(batch int) ([]string, bool) {
	var candidates, markSeen []string
	store.DbRead(func(lib *model.Library) {
		candidates, markSeen = autoScrapePickModels(lib.TrackList(), batch)
	})
	// 把本来正常（含「文件变了但无需处理」）的曲目记当前签名作基线，下一轮不再
	// 重复判定。
	if len(markSeen) > 0 {
		if err := markAutoSeen(markSeen); err != nil {
			msg := "自动刮削基线保存失败：" + err.Error()
			setAutoScrapeState("error", msg, autoStatePart("auto_baseline_save_failed", msg, nil))
			return nil, false
		}
	}
	if len(candidates) == 0 {
		msg := "没有新增、变更或待处理曲目"
		setAutoScrapeState("none", msg, autoStatePart("auto_none", msg, nil))
		return nil, false
	}
	return candidates, true
}

// autoScrapeStart 起全自动整理任务；已有同域任务时返回 nil 并落状态。
func (m *Manager) autoScrapeStart(cfg map[string]any, candidates []string) *Job {
	title := fmt.Sprintf("自动刮削（%d 首）", len(candidates))
	j := m.StartAuto(AutoRequest{
		IDs: candidates, Download: boolRef(true), LocalFix: boolRef(true),
		AlbumMatch: boolRef(true), Instrumental: boolRef(true),
		// tag_fix 尊重全局设置 tag_write（默认 false）。用户在设置页开了就自动写 tag。
		TagFix:   boolRef(store.CfgBool(cfg, "tag_write")),
		FillMeta: boolRef(true), Title: title,
		TitleCode: "auto_scrape_job", TitleParams: autoTitleParams(model.NoteParams{"n": len(candidates)}),
	}, title)
	if j == nil {
		msg := "已有全自动或扫描任务在进行，本轮跳过"
		setAutoScrapeState("auto_busy", msg, autoStatePart("auto_job_busy", msg, nil))
	}
	return j
}

// autoScrapeReport 按任务结束状态决定本轮记账与摘要。
func autoScrapeReport(j *Job, candidates []string) {
	st := j.GetStatus()
	// waitJob 超时时任务可能仍在 running；必须走快照读，不能直接读字段，
	// 否则与任务 goroutine 的 SetSummary/SetStage 构成 data race。
	view := j.Snapshot()
	s := ""
	if view.Summary != nil {
		s = core.Str(view.Summary["scope"]) + "；" + view.Stage
	}
	jobPart := jobMessagePart(view)
	var parts []autoscrapePart
	switch st {
	case "done":
		st, s, parts = autoScrapeDone(j, candidates, view, jobPart, s)
	case "cancelled":
		// 取消不记账；也不要沿用半途的 stage 文案（会拼出「首轮扫描中；已取消」）。
		s = "已取消，本轮未记账，下一轮仍会重试这些曲目"
		parts = append(parts, autoStatePart("auto_cancelled", s, nil))
	default:
		// 失败的半途结果按 error 记账；waitJob 超时（任务仍在 running）同样处理。
		st = "error"
		parts = append(parts, autoStatePart("auto_cycle_failed", s, nil))
	}
	setAutoScrapeState(st, s, parts...)
}

// autoscrapePart 是自动刮削状态摘要里的一段；JSON 字段保持旧协议。
type autoscrapePart struct {
	Code    string           `json:"code"`
	Message string           `json:"message"`
	Params  model.NoteParams `json:"params"`
}

// autoScrapeDone 处理「任务正常结束」的分支。只有正常完成才记账：失败、取消或
// 超时的半途结果绝不能写成 auto_sig，否则下一轮会以为这些曲目已处理完而永远
// 不再重试。
func autoScrapeDone(j *Job, candidates []string, view model.JobSnapshot, jobPart autoscrapePart, s string) (string, string, []autoscrapePart) {
	st := "done"
	var parts []autoscrapePart
	// 曲库写盘失败时本轮不能记账：文件一个字节没改，写 auto_sig/try 等于
	// 把「没写入」永久标成已处理，3 轮后还会放弃重试（磁盘满/只读挂载
	// 这种可恢复故障就再也修不好了）。
	saveFailed := autoSaveFailedCount(view)
	if saveFailed > 0 {
		msg := fmt.Sprintf("曲库保存失败 %d 首，本轮不记账，下一轮重试", saveFailed)
		parts = append(parts, autoStatePart("auto_save_failed", msg, model.NoteParams{"n": saveFailed}))
		return "error", msg + "；" + s, appendPart(parts, jobPart)
	}
	if err := markAutoResult(completedAutoIDs(j, candidates)); err != nil {
		parts = append(parts, autoStatePart("auto_result_save_failed", "自动刮削结果保存失败", nil))
		return "error", "自动刮削结果保存失败：" + err.Error(), parts
	}
	// done_ids 只含任务结束时真的不再需要处理的曲目；其余本轮试过但没修好的
	// 仍会按 try 计数重试，这里给用户一个「完成几首」的口径。
	if done := autoDoneIDs(j); len(done) > 0 && len(done) < len(completedAutoIDs(j, candidates)) {
		msg := fmt.Sprintf("完成 %d 首，其余仍待处理", len(done))
		parts = append(parts, autoStatePart("auto_done_partial", msg, model.NoteParams{"n": len(done)}))
		return st, msg + "；" + s, appendPart(parts, jobPart)
	}
	// 正常完成：摘要里的范围/阶段/计数都在任务消息码里，直接复用，
	// 不再为自动刮削单写一套模板。
	return st, s, appendPart(parts, jobPart)
}

// autoSaveFailedCount 返回任务快照里的曲库保存失败数。按钮路径和实时监控路径
// 必须共用同一个判定，写库失败时都不能推进 auto_sig/auto_try。
func autoSaveFailedCount(view model.JobSnapshot) int {
	if view.Summary == nil {
		return 0
	}
	n := int(core.NumOr(view.Summary["save_failed"], 0))
	if n < 0 {
		return 0
	}
	return n
}

// appendPart 追加可空的摘要段：空段直接跳过。
func appendPart(parts []autoscrapePart, p autoscrapePart) []autoscrapePart {
	if p.Code != "" {
		parts = append(parts, p)
	}
	return parts
}

// jobMessagePart 把任务快照里的 message_code / message_params 转成摘要的一段，
// 供设置页按 @job/<code> 本地化。没有码（老任务或纯数据消息）时返回零值。
func jobMessagePart(view model.JobSnapshot) autoscrapePart {
	if view.MessageCode == "" {
		return autoscrapePart{}
	}
	return autoscrapePart{Code: view.MessageCode, Message: view.Message,
		Params: model.NoteParams(core.CloneObj(view.MessageParams))}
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
func markAutoResult(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}
	return store.DbTracksChange(func(_ *model.Library, tracks []model.Track, ch *store.Change) {
		now := time.Now().Unix()
		for i := range tracks {
			if !wanted[tracks[i].ID] {
				continue
			}
			// TrackList 是浅拷贝，Extra 仍和活库共享；必须先 Clone 再改，写盘失败时内存不变。
			next := tracks[i].Clone()
			rawSig := next.Extra["sig"]
			sig := normalizeAutoSig(rawSig)
			// try 累加：auto_try_sig 锚定"当前文件版本是否为同一个"。
			// 文件被重写后 sig 变化 → try 重置为 1，清掉上代遗留的 auto_sig，
			// 否则 scan 会把新文件当成上代已放弃的版本直接跳过。
			try := 1
			if sig != "" && autoSigMatches(core.Str(next.Extra["auto_try_sig"]), rawSig) {
				try = int(core.NumOr(next.Extra["auto_try"], 0)) + 1
			} else {
				next.SetExtra("auto_sig", "")
			}
			if !AutoNeedsAction(next) {
				// 已修好：记录基线并清零重试次数，将来文件再变更时重新计数。
				next.SetExtra("auto_sig", sig)
				next.SetExtra("auto_try_sig", "")
				next.SetExtra("auto_at", now)
				next.SetExtra("auto_try", 0)
			} else {
				// 还有问题：必须推进 try 计数 + 写 auto_try_sig，让下一轮 scan 进来时
				// markAutoResult 能正确判断"这是第 N 次重试"。不写 auto_sig（除非放弃），
				// 否则 scan 看到 seen==sig 会把还没真正处理完的版本给跳过。
				next.SetExtra("auto_try", try)
				next.SetExtra("auto_try_sig", sig)
				if try >= 3 {
					// 放弃：写 auto_sig = sig，让 scan 的 seen==sig 判断直接跳过，
					// 停止自动重试；文件签名变化后仍会重新进入队列。
					next.SetExtra("auto_sig", sig)
					next.SetExtra("auto_at", now)
				}
			}
			ch.SetTrack(next.ID, next)
		}
	})
}

func AutoNeedsAction(t model.Track) bool {
	if t.Instrumental {
		return false
	}
	// 没有 .lrc（无论有没有内嵌歌词）：缺独立歌词文件，交给联网下载补一份 .lrc。
	if t.LrcPath == "" {
		return true
	}
	if t.Status == "bad" {
		return true
	}
	//
	// 只把「有自动修复动作、且未人工锁定」的 issue 算作待处理，口径与
	// scan.RecomputeStatus 一致。info 级纯提醒（inline_only / inline_mismatch /
	// tag_mismatch 仅提醒等）没有自动修复动作、manual=true，永远清不掉；若按
	// issues 非空就判待处理，这些曲目会被每轮扫描/实时监控反复塞进自动刮削，
	// 任务完成又发 webhook，表现为「一直提示 N 首自动刮削」。
	//
	// 另外：离线判重产生的 lrc_wrong 是「歌词正文完全相同，可能不是本曲的」，
	// 自动刮削没有可靠依据替用户决定保留哪一份；让它进自动任务只会反复下载/
	// 写回同样内容，刷新歌词 mtime 后又触发 fsnotify 扫描，形成死循环。保留
	// 警告展示，但不把它当自动刮削输入。
	return hasAutoActionableIssue(t)
}

func hasAutoActionableIssue(t model.Track) bool {
	for _, is := range t.Issues {
		if is.Level == "info" {
			continue
		}
		if b, _ := is.Extra["manual"].(bool); b {
			continue
		}
		if is.Fix == "" {
			continue
		}
		if is.Code == "lrc_wrong" {
			if e, ok := is.Extra["extra"].(map[string]any); ok && core.Str(e["reason"]) == "duplicate" {
				continue
			}
		}
		if !autoScrapeFixAllowed(is.Fix) {
			continue
		}
		return true
	}
	return false
}

// autoScrapeFixAllowed 判断一个本地修复动作会不会在自动刮削里真正执行。
// 自动刮削的歌词选项固定沿用默认值（zh=off、bi=std），jobs_auto_fix.go 的
// actionAllowed 会跳过 merge_bilingual / to_simplified / to_traditional。
// 这类问题（如弱提醒 bilingual_suspect、traditional_text）如果算作待处理，
// 曲目会在每次签名变化时被选中却修不动；同一轮写封面等真实修复还会改变
// 签名，实时监控接着再选一轮。双语/简繁整理仍保留给手动修复入口。
func autoScrapeFixAllowed(fix string) bool {
	switch fix {
	case "merge_bilingual", "to_simplified", "to_traditional":
		return false
	}
	return true
}

// markAutoSeen 只记录当前文件签名；写失败/没处理完的曲目在下一轮仍会因签名未变而保留。
func markAutoSeen(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	wanted := make(map[string]bool, len(ids))
	for _, id := range ids {
		wanted[id] = true
	}
	return store.DbTracksChange(func(_ *model.Library, tracks []model.Track, ch *store.Change) {
		now := time.Now().Unix()
		for i := range tracks {
			if !wanted[tracks[i].ID] {
				continue
			}
			// TrackList 是浅拷贝，Extra 仍和活库共享；必须先 Clone 再改，写盘失败时内存不变。
			next := tracks[i].Clone()
			next.SetExtra("auto_sig", normalizeAutoSig(next.Extra["sig"]))
			next.SetExtra("auto_at", now)
			ch.SetTrack(next.ID, next)
		}
	})
}

// autoStateThrottle 记录上次落盘的状态，用于合并重复上报：实时监控可能几秒
// 触发一次短周期，每轮都 UpdateConfig 会把 config.json + fsync 反复打一遍。
var autoStateThrottle = struct {
	mu      sync.Mutex
	status  string
	summary string
	at      time.Time
}{}

// autoStateRepeatWindow 同一状态（status + summary 都没变）在这个窗口内只写一次。
const autoStateRepeatWindow = 30 * time.Second

// autoStatePart 组装状态摘要里的一段：code 供前端按 @autoscrape/<code> 本地化，
// message 是中文兜底（中文界面没有模板时直接显示它）。
func autoStatePart(code, message string, params model.NoteParams) autoscrapePart {
	if code == "" {
		return autoscrapePart{}
	}
	return autoscrapePart{Code: code, Message: message,
		Params: model.NoteParams(core.CloneObj(params))}
}

// setAutoScrapeState 落盘状态与逐段摘要。parts 为空时清掉上一轮的段，
// 避免首轮失败的两段摘要一直挂到本轮完成之后。
func setAutoScrapeState(status, summary string, parts ...autoscrapePart) {
	// 后台 goroutine 与设置页 POST 可能并发写 config，必须走锁内读-改-写；
	// 串行化同时保证节流判断与落盘顺序一致。
	autoStateThrottle.mu.Lock()
	defer autoStateThrottle.mu.Unlock()
	now := time.Now()
	if status == autoStateThrottle.status && summary == autoStateThrottle.summary &&
		now.Sub(autoStateThrottle.at) < autoStateRepeatWindow {
		Logf("INFO", "Auto scrape: "+status+" "+summary)
		return
	}
	err := store.UpdateConfig(func(cfg map[string]any) error {
		a, _ := cfg["auto_scrape"].(map[string]any)
		if a == nil {
			a = model.NoteParams{}
		}
		a["last_run"] = now.Unix()
		a["last_status"] = status
		if summary != "" {
			a["last_summary"] = summary
		}
		delete(a, "last_summary_parts")
		if list := autoStatePartList(parts); len(list) > 0 {
			a["last_summary_parts"] = list
		}
		cfg["auto_scrape"] = a
		return nil
	})
	if err != nil {
		Logf("ERROR", "Failed to save auto-scrape state: "+err.Error())
		return
	}
	autoStateThrottle.status, autoStateThrottle.summary, autoStateThrottle.at = status, summary, now
	Logf("INFO", "Auto scrape: "+status+" "+summary)
}

// autoStatePartList 过滤掉空段后转成可 JSON 落盘的数组。
func autoStatePartList(parts []autoscrapePart) []autoscrapePart {
	list := make([]autoscrapePart, 0, len(parts))
	for _, p := range parts {
		if p.Code == "" {
			continue
		}
		list = append(list, p)
	}
	return list
}

// autoScrapePick 从曲库挑出本轮要跑自动刮削的曲目，同时给出只需记基线的曲目。
// 单独拆出来是为了能测：这段决定「谁进联网队列」，错误会让整库被反复重跑。
func autoScrapePickModels(tracks []model.Track, batch int) (candidates, markSeen []string) {
	order := make(map[string]string, len(tracks))
	for i := range tracks {
		t := tracks[i]
		order[t.ID] = t.Path + "|" + t.ID
		sig := t.Extra["sig"]
		seen := core.Str(t.Extra["auto_sig"])
		if autoSigMatches(seen, sig) {
			continue
		}
		// 签名变化 ≠ 需要处理。整库或大批文件的 mtime/sig 会一起变：搬库换盘、
		// 从备份复制回来、批量 chmod/touch、批量重打标签、扫描器签名口径变化。
		// 只按「seen != sig」入队的话，5000 首要跑 25 轮联网全自动，而其中绝大
		// 多数曲目本来就有歌词、没有任何 issue，等于把平台请求量、NAS IO 和
		// 前端视图重建都放大一遍。所以「文件变了但不需要处理」只推进 auto_sig
		// 基线，不进候选。
		if !AutoNeedsAction(t) {
			markSeen = append(markSeen, t.ID)
			continue
		}
		candidates = append(candidates, t.ID)
	}
	// 顺序固定：按路径（再按 id）排序后截断，积压时不会长期轮不到某些曲目。
	sort.Slice(candidates, func(i, j int) bool {
		return order[candidates[i]] < order[candidates[j]]
	})
	if batch < 1 {
		batch = 1
	}
	if len(candidates) > batch {
		candidates = candidates[:batch]
	}
	return candidates, markSeen
}

// completedAutoIDs 返回本轮「试过」的曲目集合（scope_ids），失败/仍在待处理的也在内：
// markAutoResult 需要它来判断重试次数。判断修好与否由 markAutoResult 自己读库完成。
func completedAutoIDs(j *Job, fallback []string) []string {
	if j != nil {
		if summary := j.Snapshot().Summary; summary != nil {
			if ids := parseStringList(summary["scope_ids"]); len(ids) > 0 {
				return ids
			}
		}
	}
	return fallback
}

// autoDoneIDs 返回任务结束时已不再需要处理的曲目（summary.done_ids）。
func autoDoneIDs(j *Job) []string {
	if j == nil {
		return nil
	}
	summary := j.Snapshot().Summary
	if summary == nil {
		return nil
	}
	return parseStringList(summary["done_ids"])
}

func waitJob(j *Job, timeout time.Duration) bool {
	return waitJobWithManager(Default, j, timeout)
}

func waitJobWithManager(m *Manager, j *Job, timeout time.Duration) bool {
	if j == nil {
		return true
	}
	deadline := time.Now().Add(timeout)
	// 指数退避：2s → 30s。固定 2 秒轮询在 3 小时上限下要唤醒约 5400 次，
	// 每次都取任务锁读状态；任务通常几分钟内结束，前几次 2 秒足够灵敏。
	interval := waitJobInitialInterval
	const maxInterval = waitJobMaxInterval
	for {
		switch j.GetStatus() {
		case "done", "error", "cancelled":
			return j.GetStatus() == "done"
		}
		remain := time.Until(deadline)
		if remain <= 0 {
			break
		}
		if interval > remain {
			interval = remain
		}
		time.Sleep(interval)
		if interval < maxInterval {
			interval *= 2
			if interval > maxInterval {
				interval = maxInterval
			}
		}
	}
	// 超时不能只 return，也不能立刻 finish：任务可能仍卡在 SMB/NFS 的
	// Read 里，旧 goroutine 没退出就释放槽位，下一轮扫描/自动任务会和它
	// 并发写同一批文件。这里标记僵尸并中断在途请求，槽位保留到原 goroutine
	// 真正 defer finish 为止；调用方拿到 false 会跳过本轮。
	m.markZombie(j, "任务超过 "+timeout.String()+" 没有完成，已标记取消并等待原任务退出")
	return false
}

// 注意：这里不再有 interval_minutes。常驻定时轮询早已移除（改由实时监控触发），
// 保留该字段只会让界面/接口看起来还有个定时任务。
// AutoScrapeSnapshot 返回自动刮削的当前配置与运行状态。状态是进程级的
// 单飞状态（AutoScrapeBusy），按 Manager 方法暴露便于 HTTP 层走注入依赖。
// AutoScrapeSnapshot 是自动刮削状态接口的响应体。
type AutoScrapeSnapshot struct {
	Enabled          bool          `json:"enabled"`
	MaxBatch         int           `json:"max_batch"`
	LastRun          int64         `json:"last_run"`
	LastStatus       string        `json:"last_status"`
	LastSummary      string        `json:"last_summary"`
	Busy             bool          `json:"busy"`
	LastSummaryParts []interface{} `json:"last_summary_parts,omitempty"`
}

func (m *Manager) AutoScrapeSnapshot() AutoScrapeSnapshot {
	cfg := store.LoadConfig()
	a, _ := cfg["auto_scrape"].(map[string]any)
	if a == nil {
		a = model.NoteParams{}
	}
	out := AutoScrapeSnapshot{
		Enabled:     core.Truthy(a["enabled"]),
		MaxBatch:    int(core.NumOr(a["max_batch"], 200)),
		LastRun:     int64(core.NumOr(a["last_run"], 0)),
		LastStatus:  core.Str(a["last_status"]),
		LastSummary: core.Str(a["last_summary"]),
		Busy:        AutoScrapeBusy.Load(),
	}
	// 逐段摘要：前端优先按 code 本地化，旧配置没有这个字段时回退 last_summary。
	// 走一次 CloneObj 深拷贝：config 缓存里的切片被多个读方共享，快照会每秒
	// 被序列化，不能把可变容器直接交出去。
	if list := core.AsList(a["last_summary_parts"]); len(list) > 0 {
		if cp := core.CloneObj(model.NoteParams{"parts": list}); cp != nil {
			out.LastSummaryParts, _ = cp["parts"].([]interface{})
		}
	}
	return out
}
