package jobs

// 真假无损检测：把全库「本该无损」的文件逐个过一遍频谱判定，结论写回曲目
// 记录的 lossless 字段，并给判成有损的那些挂一条 fake_lossless 问题。
//
// 与扫描分开是刻意的：这一步要解码音频、算 FFT，比扫描重得多；
// 且它不是「文件状态」，不会因为换了 .lrc 或改了标签就失效。
// 所以只在用户点按钮时跑，按文件签名（大小 + mtime）做增量，没变的直接跳过。

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/avio"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/jobruntime"
	"github.com/fanyan1026/MusicLibDoc/internal/lossless"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// losslessSlot 防止重复点「检测」同时起两个任务；作为命名 Lease 槽位由任务持有，
// ReleaseQueuedSlots 只释放本次获取的 token，扫描租约过期时通过 Revoke 强制回收。
var losslessSlot = jobruntime.NewSlot("lossless")

// LosslessJobBusy 报告是否还有检测任务在跑；测试靠它等任务收尾。
func LosslessJobBusy() bool { return losslessSlot.Held() }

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
func (m *Manager) StartLossless(force bool, limit int) *Job {
	return m.StartLosslessAlbums(force, limit, nil)
}

func (j *Job) addSlotLease(l jobruntime.Lease) {
	j.mu.Lock()
	j.slotLeases = append(j.slotLeases, l)
	j.mu.Unlock()
}

func (j *Job) releaseSlotLeases() {
	j.mu.Lock()
	leases := j.slotLeases
	j.slotLeases = nil
	j.mu.Unlock()
	for _, l := range leases {
		l.Release()
	}
}

// StartLosslessAlbums 启动检测；albumIDs 非空时只处理这些专辑里的曲目（专辑页「检测所选」），
// 为空等价于整库。limit 仍按过滤后的队列截断。
func (m *Manager) StartLosslessAlbums(force bool, limit int, albumIDs []string) *Job {
	scope := albumIDSet(albumIDs)
	// 无损检测属于会重写曲库索引的任务，必须先抢到扫描槽位再建任务；
	// 否则 kind=lossless 的任务结束时会把正在跑的扫描/整理槽位一起清掉。
	scanLease, scanMeta, ok := reserveScanJobSlot()
	if !ok {
		return nil
	}
	lease, ok := losslessSlot.TryAcquire("lossless")
	if !ok {
		scanSlot.Release(scanJobOwner, scanLease.Token())
		return nil
	}
	j := m.newJobEx("真假无损检测", "lossless", true, func(j *Job) {
		j.TitleCode = "job_lossless"
		if limit > 0 {
			j.TitleParams = model.NoteParams{"limit": limit}
		}
		// 在任务暴露到任务表前挂上槽位 lease，避免取消窗口里漏放槽位。
		j.addSlotLease(lease)
		attachScanLease(j, scanLease, scanMeta)
	})
	out := m.Submit(j, func(j *Job) {
		runLosslessScoped(j, force, limit, scope)
	})
	if out == nil {
		// Submit 已通过 ReleaseQueuedSlots 按 lease token 释放；这里只做本次 token 的
		// 幂等兜底，绝不会清掉后来任务刚获得的槽位。
		lease.Release()
	}
	return out
}

// albumIDSet 把专辑 id 列表整理成集合；空列表或全是空白时返回 nil（整库语义）。
func albumIDSet(albumIDs []string) map[string]bool {
	set := map[string]bool{}
	for _, id := range albumIDs {
		if id = strings.TrimSpace(id); id != "" {
			set[id] = true
		}
	}
	if len(set) == 0 {
		return nil
	}
	return set
}

// losslessItem 是一首待检测曲目在任务内的快照。
type losslessItem struct {
	id   string
	path string
	base model.Track // 读库时的记录，写回时用作三方合并基线
	sig  string
}

func runLossless(j *Job, force bool, limit int) {
	runLosslessScoped(j, force, limit, nil)
}

func runLosslessScoped(j *Job, force bool, limit int, scope map[string]bool) {
	cfg := store.LoadConfig()
	org := organize.ConfigFrom(cfg)
	ffmpegPath, err := resolveFFmpeg(org.FFmpegPath)
	if err != nil {
		j.LogC("error", err.Error(), "lossless_no_ffmpeg")
		j.SetStatus("error")
		return
	}
	ffprobePath := resolveFFprobe(ffmpegPath, org)

	items := collectLosslessItemsScoped(j, force, limit, scope)
	if items == nil {
		return
	}
	j.SetTotal(len(items))
	if len(items) == 0 {
		j.SetStageC("完成", "没有需要检测的曲目（都已是最新结论）", "lossless_nothing", nil)
		j.SetSummary(model.NoteParams{"total": 0, "done": 0})
		// 先释放槽位再置 done：前端看到 done 立刻再点检测时不该被 409 卡一下。
		j.ReleaseQueuedSlots()
		j.SetStatus("done")
		return
	}
	j.SetStageC("分析", fmt.Sprintf("逐首抽样频谱（%d 首）", len(items)), "lossless_analyze", model.NoteParams{"total": len(items)})

	sink := newLosslessSink(j)
	runLosslessItems(j, items, sink, ffmpegPath, ffprobePath)
	unsaved := sink.finish()
	// 全库分析完之后再做一遍专辑层的一致性标记：这一步要看同专辑其它曲目的
	// 结论，必须等它们都落库。
	albumHinted, albumFailed := applyAlbumConsistency(j, scope)

	sum := sink.summary(len(items))
	sum["album_hinted"] = albumHinted
	if unsaved > 0 {
		sum["save_failed"] = unsaved
	}
	j.SetSummary(sum)
	if j.stopRequested() {
		j.SetStatus("cancelled")
		return
	}
	if unsaved > 0 || albumFailed {
		msg := fmt.Sprintf("检测 %d 首，但写库失败：%d 首结论未保存", sink.doneCount(), unsaved)
		if albumFailed {
			msg += "；专辑一致性线索未全部保存"
		}
		j.SetStageC("失败", msg, "lossless_save_failed", model.NoteParams{"done": sink.doneCount(), "save_failed": unsaved})
		j.ReleaseQueuedSlots()
		j.SetStatus("error")
		return
	}
	j.SetStageC("完成", fmt.Sprintf("检测 %d 首：可疑 %d、升频 %d、有损 %d",
		sink.doneCount(), sum["suspect"], sum["upsampled"], sum["fake"]),
		"lossless_done", model.NoteParams{"done": sink.doneCount(), "fake": sum["fake"]})
	// 同扫描任务：先放槽位再置 done，避免前端看到 done 后重新点检测拿到 409。
	j.ReleaseQueuedSlots()
	j.SetStatus("done")
}

// runLosslessItems 按 losslessWorkers 并发把每首丢给 sink.process。
func runLosslessItems(j *Job, items []losslessItem, sink *losslessSink, ffmpegPath, ffprobePath string) {
	var wg sync.WaitGroup
	sem := make(chan struct{}, losslessWorkers)
	for _, it := range items {
		if j.stopRequested() {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(it losslessItem) {
			defer wg.Done()
			defer func() { <-sem }()
			defer store.RecoverLog("无损检测", nil)
			sink.process(ffmpegPath, ffprobePath, it, len(items))
		}(it)
	}
	wg.Wait()
}

// losslessPending 是一条已分析、等待成功写库后才计入 done 的结果。
type losslessPending struct {
	rec   model.Track
	base  model.Track
	level string
	event jobDoneItem
	total int
}

// losslessSink 汇总并发探测的结果：计数、攒批写库、发事件。
// 单独成类型是为了让 runLossless 只保留编排，锁与攒批细节留在这一处。
type losslessSink struct {
	j       *Job
	mu      sync.Mutex
	counts  map[string]int
	done    int
	failed  int
	unsaved int
	pending []losslessPending
}

func newLosslessSink(j *Job) *losslessSink {
	return &losslessSink{j: j, counts: map[string]int{},
		pending: make([]losslessPending, 0, losslessSaveEvery)}
}

func (s *losslessSink) doneCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.done
}

// flushLocked 写出攒批；调用方必须持锁。失败时保留待写数据，不把它当成已保存。
func (s *losslessSink) flushLocked() bool {
	if len(s.pending) == 0 {
		return true
	}
	// 槽位租约被回收后旧 worker 不能再写曲库，保留 pending 让上层看到 failed。
	if !s.j.scanSlotLeaseValid() {
		return false
	}
	recs := make([]model.Track, len(s.pending))
	bases := make([]model.Track, len(s.pending))
	for i, p := range s.pending {
		recs[i] = p.rec
		bases[i] = p.base
	}
	if err := saveTracks(s.j.tracks(), recs, bases); err != nil {
		s.j.LogC("warn", "写库失败："+err.Error(), "lossless_save_failed")
		return false
	}
	for _, p := range s.pending {
		s.done++
		s.counts[p.level]++
		s.j.EmitItem(EventDone, model.NoteParams(p.event.toParams()))
		s.j.TickC(s.done, fmt.Sprintf("%d/%d 首", s.done, p.total), "lossless_tick",
			model.NoteParams{"done": s.done, "total": p.total})
	}
	s.pending = s.pending[:0]
	return true
}

// finish 收尾时把最后一批写出去，返回未能持久化的首数。
func (s *losslessSink) finish() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.flushLocked()
	s.unsaved = len(s.pending)
	return s.unsaved
}

// process 处理一首：探测、改写记录字段、按需变更 issue，最后攒批与上报进度。
func (s *losslessSink) process(ffmpegPath, ffprobePath string, it losslessItem, total int) {
	if s.j.stopRequested() {
		return
	}
	v, err := lossless.Probe(ffmpegPath, ffprobePath, it.path)
	if err != nil {
		s.mu.Lock()
		s.failed++
		s.mu.Unlock()
		s.j.EmitItem(EventFailed, model.NoteParams(jobIssueItem{
			ID: it.id, Name: filepath.Base(it.path), Action: "频谱分析",
			Reason: err.Error(), ReasonCode: "lossless_probe_failed",
		}.toParams()))
		return
	}
	if s.j.stopRequested() {
		return
	}
	rec := core.CopyObj(it.base.Obj())
	rec["lossless"] = verdictInfo(v, it.sig).toObj()
	// 判成有损才挂问题；其余结论只作为字段展示，不推进「待处理」列表。
	if v.Level == lossless.LevelFake {
		scan.AddIssue(rec, "fake_lossless", "major", losslessDetail(v), "", model.NoteParams{"cutoff_hz": core.Round1NonNeg(v.CutoffHz)})
	} else {
		scan.DropIssue(rec, "fake_lossless")
	}

	s.mu.Lock()
	s.pending = append(s.pending, losslessPending{
		rec: model.TrackFromObj(rec), base: it.base, level: v.Level, total: total,
		event: jobDoneItem{
			ID: it.id, Name: filepath.Base(it.path), Action: "频谱分析",
			Details: losslessDetail(v),
		},
	})
	shouldFlush := len(s.pending) >= losslessSaveEvery
	if shouldFlush {
		s.flushLocked()
	}
	s.mu.Unlock()
}

func (s *losslessSink) summary(total int) model.NoteParams {
	s.mu.Lock()
	defer s.mu.Unlock()
	return model.NoteParams{
		"total": total, "done": s.done, "failed": s.failed,
		"ok": s.counts[lossless.LevelOK], "suspect": s.counts[lossless.LevelSuspect],
		"upsampled": s.counts[lossless.LevelUpsampled], "fake": s.counts[lossless.LevelFake],
		"unknown": s.counts[lossless.LevelUnknown],
	}
}

// collectLosslessItems 选出这次要检测的曲目：只看无损扩展名，按签名跳过已有结论。
// 返回 nil 表示任务已取消（调用方直接返回，不要再往下写库）。
func collectLosslessItems(j *Job, force bool, limit int) []losslessItem {
	return collectLosslessItemsScoped(j, force, limit, nil)
}

// collectLosslessItemsScoped 同 collectLosslessItems；scope 非空时只选这些专辑的曲目。
func collectLosslessItemsScoped(j *Job, force bool, limit int, scope map[string]bool) []losslessItem {
	lib := dbSnapshot()
	items := make([]losslessItem, 0, len(lib.Tracks))
	skipped := 0
	for _, t := range lib.TrackList() {
		if j.stopRequested() {
			return nil
		}
		if scope != nil && !scope[t.AlbumID] {
			continue
		}
		path := t.Path
		if path == "" || !losslessExts[strings.ToLower(filepath.Ext(path))] {
			continue
		}
		sig := audioSig(path)
		if sig == "" {
			// stat 不到：文件可能刚被移走/盘掉线，交给下一次扫描处理。
			skipped++
			continue
		}
		if !force {
			if old, ok := losslessInfoFromObj(t.Extra["lossless"]); ok && old.Sig == sig {
				skipped++
				continue
			}
		}
		items = append(items, losslessItem{id: t.ID, path: path, base: t, sig: sig})
		if limit > 0 && len(items) >= limit {
			break
		}
	}
	if skipped > 0 {
		j.LogP("info", fmt.Sprintf("跳过 %d 首（已是最新结论或文件不可读）", skipped),
			"lossless_skipped", model.NoteParams{"skipped": skipped})
	}
	return items
}

// audioSig 是「这份音频有没有变过」的廉价签名：大小 + mtime。
// 不用内容哈希：全库算哈希本身就要把几百 GB 读一遍，和检测一样贵。
func audioSig(path string) string {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return ""
	}
	return fmt.Sprintf("%d-%d", st.Size(), st.ModTime().UnixNano())
}

// losslessInfo 是落库的频谱判定结论。存储与旧 JSON 协议仍以 map 保存，
// 但在任务内部统一按结构体读写，字段语义和默认值只在一处维护。
type losslessInfo struct {
	Level      string
	CutoffHz   float64
	NyquistHz  float64
	CliffDB    float64
	HFDB       float64
	EffBits    int
	Channel    string
	Channels   int
	Bits       int
	Reasons    []string
	Sig        string
	At         int64
	AnalyzedAt string
}

func verdictInfo(v lossless.Verdict, sig string) losslessInfo {
	return losslessInfo{
		Level:      v.Level,
		CutoffHz:   core.Round1NonNeg(v.CutoffHz),
		NyquistHz:  core.Round1NonNeg(v.NyquistHz),
		CliffDB:    core.Round1NonNeg(v.CliffDB),
		HFDB:       core.Round1NonNeg(v.HFAttenuationDB),
		EffBits:    v.EffectiveBits,
		Channel:    v.Channel,
		Channels:   v.ContainerChannels,
		Bits:       v.ContainerBits,
		Reasons:    append([]string(nil), v.Reasons...),
		Sig:        sig,
		At:         time.Now().Unix(),
		AnalyzedAt: time.Now().Format("2006-01-02 15:04"),
	}
}

// toObj 转成可入库的类型化参数。字段名用 snake_case，与 JSON 输出、前端读取保持一致。
func (v losslessInfo) toObj() model.NoteParams {
	reasons := make([]string, 0, len(v.Reasons))
	reasons = append(reasons, v.Reasons...)
	return model.NoteParams{
		"level":       v.Level,
		"cutoff_hz":   v.CutoffHz,
		"nyquist_hz":  v.NyquistHz,
		"cliff_db":    v.CliffDB,
		"hf_db":       v.HFDB,
		"eff_bits":    v.EffBits,
		"channel":     v.Channel,
		"channels":    v.Channels,
		"bits":        v.Bits,
		"reasons":     reasons,
		"sig":         v.Sig,
		"at":          v.At,
		"analyzed_at": v.AnalyzedAt,
	}
}

func losslessInfoFromObj(raw any) (losslessInfo, bool) {
	var m map[string]any
	switch x := raw.(type) {
	case map[string]any:
		m = x
	case model.NoteParams:
		m = x
	default:
		return losslessInfo{}, false
	}
	return losslessInfo{
		Level:      core.Str(m["level"]),
		CutoffHz:   core.NumOr(m["cutoff_hz"], 0),
		NyquistHz:  core.NumOr(m["nyquist_hz"], 0),
		CliffDB:    core.NumOr(m["cliff_db"], 0),
		HFDB:       core.NumOr(m["hf_db"], 0),
		EffBits:    int(core.NumOr(m["eff_bits"], 0)),
		Channel:    core.Str(m["channel"]),
		Channels:   int(core.NumOr(m["channels"], 0)),
		Bits:       int(core.NumOr(m["bits"], 0)),
		Reasons:    reasonsOf(m["reasons"]),
		Sig:        core.Str(m["sig"]),
		At:         int64(core.NumOr(m["at"], 0)),
		AnalyzedAt: core.Str(m["analyzed_at"]),
	}, true
}

func (v losslessInfo) hasReason(code string) bool {
	for _, r := range v.Reasons {
		if r == code {
			return true
		}
	}
	return false
}

// issueDetail 由存量结论重建问题描述，供扫描后复原 issue 使用。
func (v losslessInfo) issueDetail() string {
	if v.CutoffHz > 0 {
		return fmt.Sprintf("疑似有损转码（内容止于 %.1fkHz）", v.CutoffHz/1000)
	}
	return "疑似有损转码（容器内编码为有损格式）"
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
// 专辑一致性线索实现见 jobs_lossless_album.go。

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

// ResolveFFmpegPair 按与检测任务相同的顺序解析 ffmpeg/ffprobe：设置项优先，
// 其次 PATH 与 NAS 候选。
// 只读接口（频谱、时频谱）复用它，避免出现「检测能跑、点开频谱 503」——
// 设置页填了完整路径但 PATH 里没有时，两处必须给出同一个答案。
func ResolveFFmpegPair() (string, string) {
	cfg := store.LoadConfig()
	org := organize.ConfigFrom(cfg)
	ff, err := resolveFFmpeg(org.FFmpegPath)
	if err != nil || ff == "" {
		return "", ""
	}
	return ff, resolveFFprobe(ff, org)
}

// resolveFFprobe 找与 ffmpeg 配套的 ffprobe：先看同目录，再走 PATH/NAS 候选。
// 容器里两者通常一起装，同目录判断能避免 PATH 里版本不一致。
func resolveFFprobe(ffmpegPath string, org organize.Config) string {
	if org.FFprobePath != "" {
		return org.FFprobePath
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
