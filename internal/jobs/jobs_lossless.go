package jobs

// 真假无损检测：把全库「本该无损」的文件逐个过一遍频谱判定，结论写回曲目
// 记录的 lossless 字段，并给判成有损的那些挂一条 fake_lossless 问题。
//
// 与扫描分开是刻意的：这一步要解码音频、算 FFT，比扫描重得多；
// 且它不是「文件状态」，不会因为换了 .lrc 或改了标签就失效。
// 所以只在用户点按钮时跑，按文件签名（大小 + mtime）做增量，没变的直接跳过。

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/avio"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/lossless"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// losslessJobRunning 防止重复点「检测」同时起两个任务。
// 与 regionJobRunning 一样，由 ReleaseQueuedSlots 在任务真正收尾时释放。
var losslessJobRunning atomic.Bool

// LosslessJobBusy 报告是否还有检测任务在跑；测试靠它等任务收尾。
func LosslessJobBusy() bool { return losslessJobRunning.Load() }

const (
	// losslessWorkers 是并发探测数。单首只解 3 段各 8 秒，瓶颈在磁盘随机读；
	// NAS 上 3 路已经能吃满千兆网盘，再多会把扫描/试听的正常读拖慢。
	losslessWorkers = 3

	// losslessSaveEvery 是攒多少首写一次库。写库要拿曲库写锁，逐首写会与
	// 前端每次刷新抢锁；攒批也让异常中断时已完成的结论不丢太多。
	losslessSaveEvery = 20
)

// losslessExts 是「本应无损」的扩展名。有损格式（mp3/aac/ogg/opus/wma）不进
// 检测队列——它们天生有损，列为「假无损」没有意义，只会把结果刷满噪音。
var losslessExts = map[string]bool{
	".flac": true, ".ape": true, ".wav": true, ".aif": true, ".aiff": true,
	".alac": true, ".m4a": true, ".mp4": true, ".dsf": true, ".dff": true,
	".tta": true, ".wv": true, ".tak": true, ".shn": true, ".ofr": true,
}

// LosslessVerdict 是写进曲目记录的判定结果。字段名与前端对齐，改动要同步 i18n 与前端。
type LosslessVerdict struct {
	Level      string   `json:"level"`
	CutoffHz   float64  `json:"cutoff_hz"`
	NyquistHz  float64  `json:"nyquist_hz"`
	Rate       int      `json:"rate"`
	CliffDB    float64  `json:"cliff_db"`
	HFDB       float64  `json:"hf_db"`
	EffBits    int      `json:"eff_bits"`
	Channel    string   `json:"channel"`
	Reasons    []string `json:"reasons"`
	Sig        string   `json:"sig"`
	At         int64    `json:"at"`
	DurationS  float64  `json:"duration_s"`
	AnalyzedAt string   `json:"analyzed_at"`
}

// StartLossless 启动全库/增量检测。force 为真时忽略已有结论全部重算；
// limit > 0 时只处理前 limit 首（给「先拿一小批试试」用）。
func StartLossless(force bool, limit int) *Job {
	// 无损检测属于会重写曲库索引的任务，必须先抢到扫描槽位再建任务；
	// 否则 kind=lossless 的任务结束时会把正在跑的扫描/整理槽位一起清掉。
	if !ScanJobBusy.CompareAndSwap(false, true) {
		return nil
	}
	if !losslessJobRunning.CompareAndSwap(false, true) {
		ScanJobBusy.Store(false)
		return nil
	}
	j := NewJobC("真假无损检测", "lossless", "job_lossless", nil)
	if limit > 0 {
		j.TitleParams = core.Obj{"limit": limit}
	}
	out := Default.Submit(j, func(j *Job) {
		runLossless(j, force, limit)
	})
	if out == nil {
		// 队列满（不会执行闭包）时别把运行标志留在里面。
		losslessJobRunning.Store(false)
		ScanJobBusy.Store(false)
	}
	return out
}

// losslessItem 是一首待检测曲目在任务内的快照。
type losslessItem struct {
	id   string
	path string
	base core.Obj // 读库时的记录，写回时用作三方合并基线
	sig  string
}

func runLossless(j *Job, force bool, limit int) {
	cfg := store.LoadConfig()
	org, _ := cfg["organize"].(core.Obj)
	ffmpegPath, err := resolveFFmpeg(core.Str(org["ffmpeg_path"]))
	if err != nil {
		j.LogC("error", err.Error(), "lossless_no_ffmpeg")
		j.SetStatus("error")
		return
	}
	ffprobePath := resolveFFprobe(ffmpegPath, org)

	items := collectLosslessItems(j, force, limit)
	if items == nil {
		return
	}
	j.SetTotal(len(items))
	if len(items) == 0 {
		j.SetStageC("完成", "没有需要检测的曲目（都已是最新结论）", "lossless_nothing", nil)
		j.SetSummary(core.Obj{"total": 0, "done": 0})
		// 先释放槽位再置 done：前端看到 done 立刻再点检测时不该被 409 卡一下。
		j.ReleaseQueuedSlots()
		j.SetStatus("done")
		return
	}
	j.SetStageC("分析", fmt.Sprintf("逐首抽样频谱（%d 首）", len(items)), "lossless_analyze", core.Obj{"total": len(items)})

	sink := newLosslessSink(j)
	runLosslessItems(j, items, sink, ffmpegPath, ffprobePath)
	sink.finish()
	// 全库分析完之后再做一遍专辑层的一致性标记：这一步要看同专辑其它曲目的
	// 结论，必须等它们都落库。
	albumHinted := applyAlbumConsistency(j)

	sum := sink.summary(len(items))
	sum["album_hinted"] = albumHinted
	j.SetSummary(sum)
	if j.Cancelled() {
		j.SetStatus("cancelled")
		return
	}
	j.SetStageC("完成", fmt.Sprintf("检测 %d 首：可疑 %d、升频 %d、有损 %d",
		sink.doneCount(), sum["suspect"], sum["upsampled"], sum["fake"]),
		"lossless_done", core.Obj{"done": sink.doneCount(), "fake": sum["fake"]})
	// 同扫描任务：先放槽位再置 done，避免前端看到 done 后重新点检测拿到 409。
	j.ReleaseQueuedSlots()
	j.SetStatus("done")
}

// runLosslessItems 按 losslessWorkers 并发把每首丢给 sink.process。
func runLosslessItems(j *Job, items []losslessItem, sink *losslessSink, ffmpegPath, ffprobePath string) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, losslessWorkers)
	for _, it := range items {
		if j.Cancelled() {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(it losslessItem) {
			defer wg.Done()
			defer func() { <-sem }()
			sink.process(ffmpegPath, ffprobePath, it, len(items))
		}(it)
	}
	wg.Wait()
}

// losslessSink 汇总并发探测的结果：计数、攒批写库、发事件。
// 单独成类型是为了让 runLossless 只保留编排，锁与攒批细节留在这一处。
type losslessSink struct {
	j           *Job
	mu          sync.Mutex
	counts      map[string]int
	done        int
	failed      int
	pending     []core.Obj
	pendingBase []core.Obj
}

func newLosslessSink(j *Job) *losslessSink {
	return &losslessSink{j: j, counts: map[string]int{},
		pending:     make([]core.Obj, 0, losslessSaveEvery),
		pendingBase: make([]core.Obj, 0, losslessSaveEvery)}
}

func (s *losslessSink) doneCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.done
}

// flushLocked 写出手上攒的批；调用方必须持锁。签名不含锁，避免误用成无锁路径。
func (s *losslessSink) flushLocked() {
	if len(s.pending) == 0 {
		return
	}
	if err := SaveTrackBatch(s.pending, s.pendingBase); err != nil {
		s.j.LogC("warn", "写库失败："+err.Error(), "lossless_save_failed")
		return
	}
	s.pending = s.pending[:0]
	s.pendingBase = s.pendingBase[:0]
}

// finish 收尾时把最后一批写出去。
func (s *losslessSink) finish() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.flushLocked()
}

// process 处理一首：探测、改写记录字段、按需变更 issue，最后攒批与上报进度。
func (s *losslessSink) process(ffmpegPath, ffprobePath string, it losslessItem, total int) {
	if s.j.Cancelled() {
		return
	}
	v, err := lossless.Probe(ffmpegPath, ffprobePath, it.path)
	if err != nil {
		s.mu.Lock()
		s.failed++
		s.mu.Unlock()
		s.j.EmitItem(EventFailed, core.Obj{
			"id": it.id, "name": filepath.Base(it.path),
			"action": "频谱分析", "reason": err.Error(), "reason_code": "lossless_probe_failed",
		})
		return
	}
	rec := CopyObj(it.base)
	rec["lossless"] = verdictObj(v, it.sig)
	// 判成有损才挂问题；其余结论只作为字段展示，不推进「待处理」列表。
	if v.Level == lossless.LevelFake {
		scan.AddIssue(rec, "fake_lossless", "major", losslessDetail(v), "", core.Obj{"cutoff_hz": round1(v.CutoffHz)})
	} else {
		scan.DropIssue(rec, "fake_lossless")
	}

	s.mu.Lock()
	s.done++
	s.counts[v.Level]++
	s.pending = append(s.pending, rec)
	s.pendingBase = append(s.pendingBase, it.base)
	shouldFlush := len(s.pending) >= losslessSaveEvery
	if shouldFlush {
		s.flushLocked()
	}
	n := s.done
	s.mu.Unlock()

	s.j.EmitItem(EventDone, core.Obj{
		"id": it.id, "name": filepath.Base(it.path), "action": "频谱分析",
		"details": losslessDetail(v),
	})
	s.j.TickC(n, fmt.Sprintf("%d/%d 首", n, total), "lossless_tick", core.Obj{"done": n, "total": total})
}

func (s *losslessSink) summary(total int) core.Obj {
	s.mu.Lock()
	defer s.mu.Unlock()
	return core.Obj{
		"total": total, "done": s.done, "failed": s.failed,
		"ok": s.counts[lossless.LevelOK], "suspect": s.counts[lossless.LevelSuspect],
		"upsampled": s.counts[lossless.LevelUpsampled], "fake": s.counts[lossless.LevelFake],
		"unknown": s.counts[lossless.LevelUnknown],
	}
}

// collectLosslessItems 选出这次要检测的曲目：只看无损扩展名，按签名跳过已有结论。
// 返回 nil 表示任务已取消（调用方直接返回，不要再往下写库）。
func collectLosslessItems(j *Job, force bool, limit int) []losslessItem {
	db := dbSnapshot()
	tracks := store.DbTracks(db)
	ids := make([]string, 0, len(tracks))
	for id := range tracks {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	items := make([]losslessItem, 0, len(ids))
	skipped := 0
	for _, id := range ids {
		if j.Cancelled() {
			return nil
		}
		rec, _ := tracks[id].(core.Obj)
		if rec == nil {
			continue
		}
		path := core.Str(rec["path"])
		if path == "" || !losslessExts[strings.ToLower(filepath.Ext(path))] {
			continue
		}
		sig := audioSig(path, rec)
		if sig == "" {
			// stat 不到：文件可能刚被移走/盘掉线，交给下一次扫描处理。
			skipped++
			continue
		}
		if !force {
			if old, ok := rec["lossless"].(core.Obj); ok && core.Str(old["sig"]) == sig {
				skipped++
				continue
			}
		}
		items = append(items, losslessItem{id: id, path: path, base: rec, sig: sig})
		if limit > 0 && len(items) >= limit {
			break
		}
	}
	if skipped > 0 {
		j.LogP("info", fmt.Sprintf("跳过 %d 首（已是最新结论或文件不可读）", skipped),
			"lossless_skipped", core.Obj{"skipped": skipped})
	}
	return items
}

// audioSig 是「这份音频有没有变过」的廉价签名：大小 + mtime。
// 不用内容哈希：全库算哈希本身就要把几百 GB 读一遍，和检测一样贵。
func audioSig(path string, rec core.Obj) string {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return ""
	}
	return fmt.Sprintf("%d-%d", st.Size(), st.ModTime().Unix())
}

// verdictObj 把判定结果转成可入库的 map。字段名用 snake_case，
// 与 JSON 输出、前端读取保持一致。
func verdictObj(v lossless.Verdict, sig string) core.Obj {
	reasons := make([]interface{}, 0, len(v.Reasons))
	for _, r := range v.Reasons {
		reasons = append(reasons, r)
	}
	return core.Obj{
		"level":       v.Level,
		"cutoff_hz":   round1(v.CutoffHz),
		"nyquist_hz":  round1(v.NyquistHz),
		"cliff_db":    round1(v.CliffDB),
		"hf_db":       round1(v.HFAttenuationDB),
		"eff_bits":    v.EffectiveBits,
		"channel":     v.Channel,
		"channels":    v.ContainerChannels,
		"bits":        v.ContainerBits,
		"reasons":     reasons,
		"sig":         sig,
		"at":          time.Now().Unix(),
		"analyzed_at": time.Now().Format("2006-01-02 15:04"),
	}
}

// applyAlbumConsistency 给「同专辑里已有确定有损/升频曲目」的专辑打一条线索。
//
// 混源专辑（同一张碟里既有 ok 又有 fake）是中文化曲库里最典型的坏样本：
// 整碟抓下来，其中一两首是后来补的盗版源。那些补进去的曲目自己会判 fake，
// 剩下的 ok 曲目往往没问题；但反过来也有「整碟都来自同一份假源、只有一首
// 因为恰好有硬墙被抓到」的情况——这时同专辑的其它 ok 曲目最该复核。
//
// 单曲证据不足以改结论，所以这里只加 reason（album_mixed_source），不改等级：
// 让列表能筛、人工能看见，而不是把 792 首一次全标成嫌疑。
//
// 阈值：专辑已分析 ≥4 首、确定有损/升频 ≥2 首、占比 ≥1/3。实测全库命中
// 29 张专辑、103 首 ok——面不大，但正是「来源不一致」最集中的那批。
func applyAlbumConsistency(j *Job) int {
	db := dbSnapshot()
	tracks := store.DbTracks(db)
	ids := make([]string, 0, len(tracks))
	for id := range tracks {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	albums, levels := albumLosslessStats(tracks, ids)
	hinted := 0
	pending := make([]core.Obj, 0, losslessSaveEvery)
	base := make([]core.Obj, 0, losslessSaveEvery)
	flush := func() {
		if len(pending) == 0 {
			return
		}
		if err := SaveTrackBatch(pending, base); err != nil {
			j.LogC("warn", "写库失败："+err.Error(), "lossless_save_failed")
		}
		pending = pending[:0]
		base = base[:0]
	}
	for _, id := range ids {
		if j.Cancelled() {
			break
		}
		rec, _ := tracks[id].(core.Obj)
		if rec == nil || levels[id] != lossless.LevelOK {
			continue
		}
		s := albums[core.Str(rec["album_id"])]
		if s == nil || s.analyzed < 4 || s.bad < 2 || s.bad*3 < s.analyzed {
			continue
		}
		v, ok := rec["lossless"].(core.Obj)
		if !ok || hasReason(v["reasons"], lossless.ReasonAlbumMixedSource) {
			continue
		}
		rec2 := CopyObj(rec)
		v2 := CopyObj(v)
		v2["reasons"] = append(reasonsOf(v["reasons"]), lossless.ReasonAlbumMixedSource)
		rec2["lossless"] = v2
		pending = append(pending, rec2)
		base = append(base, rec)
		hinted++
		if len(pending) >= losslessSaveEvery {
			flush()
		}
	}
	flush()
	if hinted > 0 {
		j.LogP("info", fmt.Sprintf("专辑一致性：%d 首判 ok 的曲目，所在专辑有确定有损曲目（已加线索）",
			hinted), "lossless_album_mixed", core.Obj{"hinted": hinted})
	}
	return hinted
}

// albumStat 是单张专辑的已分析首数与确定坏样本首数。
type albumStat struct{ analyzed, bad int }

// albumLosslessStats 扫一遍曲库，汇总每张专辑的判定分布，并记下每首的等级。
func albumLosslessStats(tracks map[string]any, ids []string) (map[string]*albumStat, map[string]string) {
	albums := map[string]*albumStat{}
	levels := map[string]string{}
	for _, id := range ids {
		rec, _ := tracks[id].(core.Obj)
		if rec == nil {
			continue
		}
		lv := losslessLevel(rec)
		if lv == "" {
			continue
		}
		aid := core.Str(rec["album_id"])
		if aid == "" {
			continue
		}
		levels[id] = lv
		s := albums[aid]
		if s == nil {
			s = &albumStat{}
			albums[aid] = s
		}
		s.analyzed++
		if lv == lossless.LevelFake || lv == lossless.LevelUpsampled {
			s.bad++
		}
	}
	return albums, levels
}

// losslessLevel 取曲目记录里的判定等级，没有结论时返回空串。
func losslessLevel(rec core.Obj) string {
	if v, ok := rec["lossless"].(core.Obj); ok {
		return core.Str(v["level"])
	}
	return ""
}

// reasonsOf 把库里的 reasons（[]interface{}）转成 []string，供追加与判断用。
func reasonsOf(raw interface{}) []string {
	out := make([]string, 0, 8)
	switch v := raw.(type) {
	case []interface{}:
		for _, x := range v {
			if s := core.Str(x); s != "" {
				out = append(out, s)
			}
		}
	case []string:
		out = append(out, v...)
	}
	return out
}

// hasReason 判断原因列表里是否已含某个码（重复打标会让记录越写越脏）。
func hasReason(raw interface{}, code string) bool {
	for _, r := range reasonsOf(raw) {
		if r == code {
			return true
		}
	}
	return false
}

// losslessDetail 是给人看的一句话结论。
func losslessDetail(v lossless.Verdict) string {
	switch v.Level {
	case lossless.LevelFake:
		if v.CutoffHz > 0 {
			return fmt.Sprintf("疑似有损转码（内容止于 %.1fkHz，落差 %.0fdB）", v.CutoffHz/1000, v.CliffDB)
		}
		return "疑似有损转码（容器内编码为有损格式）"
	case lossless.LevelUpsampled:
		return fmt.Sprintf("升频嫌疑（容器 %.1fkHz，内容止于 %.1fkHz）", v.NyquistHz/1000, v.CutoffHz/1000)
	case lossless.LevelSuspect:
		if v.CutoffHz > 0 {
			return fmt.Sprintf("存疑（截止 %.1fkHz，落差 %.0fdB）", v.CutoffHz/1000, v.CliffDB)
		}
		return fmt.Sprintf("存疑（无断崖，但高频缩水 %.0fdB）", v.HFAttenuationDB)
	case lossless.LevelUnknown:
		return "无法判定（时长过短或没有可用信号）"
	default:
		return "无损"
	}
}

// losslessIssueDetail 由存量结论重建问题描述，供扫描后复原 issue 使用。
func losslessIssueDetail(v core.Obj) string {
	cut := core.NumOr(v["cutoff_hz"], -1)
	if cut > 0 {
		return fmt.Sprintf("疑似有损转码（内容止于 %.1fkHz）", cut/1000)
	}
	return "疑似有损转码（容器内编码为有损格式）"
}

// ResolveFFmpegPair 按与检测任务相同的顺序解析 ffmpeg/ffprobe：设置项优先，
// 其次 PATH 与 NAS 候选。
// 只读接口（频谱、时频谱）复用它，避免出现「检测能跑、点开频谱 503」——
// 设置页填了完整路径但 PATH 里没有时，两处必须给出同一个答案。
func ResolveFFmpegPair() (string, string) {
	cfg := store.LoadConfig()
	org, _ := cfg["organize"].(core.Obj)
	ff, err := resolveFFmpeg(core.Str(org["ffmpeg_path"]))
	if err != nil || ff == "" {
		return "", ""
	}
	return ff, resolveFFprobe(ff, org)
}

// resolveFFprobe 找与 ffmpeg 配套的 ffprobe：先看同目录，再走 PATH/NAS 候选。
// 容器里两者通常一起装，同目录判断能避免 PATH 里版本不一致。
func resolveFFprobe(ffmpegPath string, org core.Obj) string {
	if p := strings.TrimSpace(core.Str(org["ffprobe_path"])); p != "" {
		return p
	}
	dir := filepath.Dir(ffmpegPath)
	for _, name := range []string{"ffprobe", "ffprobe.exe"} {
		cand := filepath.Join(dir, name)
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand
		}
	}
	if p := avio.FindFFprobe(); p != "" {
		return p
	}
	// 找不到就如实返回空串：编一个「同目录/ffprobe」出来会让调用方的
	// 「== ""」判断失效，错误推迟到真正执行时才暴露，还每次请求都试一遍不存在的路径。
	return ""
}

func round1(f float64) float64 {
	if f < 0 {
		return -1
	}
	return math.Round(f*10) / 10
}
