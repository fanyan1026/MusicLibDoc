// Package match 负责歌词与专辑候选的匹配打分。
package match

// 选一份「最贴这首音频」的平台歌词（等值移植 1.8.38 的 core/choose.py）。
//
// 1) 平台曲目表已定位到单曲 id（整张对齐拿到 song_id）→ 按 id 直取，覆盖合格就用；
// 2) 否则多源检索 → 抓前 N 个候选正文 → 先按「时间轴能否铺满音频」分档，再按分数挑；
// 3) 覆盖都偏低时，用平台曲目表的原条目兜底（加长版尾声常有大段纯音乐，覆盖低不代表错）。
// 4) trusted=True（专辑版本与本地曲目一一对上）时不再用匹配度/覆盖率卡候选。

import (
	"fmt"
	"sort"
	"strconv"
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/albumdetail"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

type Candidate = core.Candidate
type Quality = core.Quality
type Enriched = core.Enriched

// 以下回调默认直连底层实现，测试可在同包内替换以注入固定数据。
var (
	// TrackSlotMap 把本地曲目对齐到平台曲目表槽位；默认直连 internal/albumslot，
	// 测试可在同包内替换以注入固定槽位。
	TrackSlotMap = defaultTrackSlotMap
)

var (
	// loadAlbumMeta 默认直接读 store；测试可在同包内替换以隔离数据库。
	loadAlbumMeta = store.LoadAlbumMeta
	// trackList 默认直接读曲库仓储；测试可在同包内替换以隔离数据库。
	trackList = func() []model.Track {
		var out []model.Track
		library.Tracks.Each(func(t model.Track) { out = append(out, t) })
		return out
	}
)

// PickResult 是候选选择结果。
type PickResult struct {
	Cand    Candidate
	Text    string
	Quality Quality
	Score   float64
	How     string // album_perfect / direct / direct_lowcov / search / album_perfect_lowcov / slot_fallback
	// Err 只在「平台直取时网络/风控失败」这类可重试错误上非空；此时 Text 为空，
	// 调用方应把它算作失败而不是「平台没有歌词」。
	Err error
	// Trans 表示选中的正文里已合入平台官方译文（网易云 tlyric / QQ trans）。
	// 上层据此在曲目记录上写 lrc_trans，后续判定双语时它是最硬的证据。
	Trans bool
}

func noopLog(string, string) {}

// AlbumTracks 取某张专辑下的本地曲目。
func AlbumTracks(albumID string) []model.Track {
	if trackList == nil {
		return nil
	}
	var out []model.Track
	for _, t := range trackList() {
		if t.AlbumID == albumID {
			out = append(out, t)
		}
	}
	return out
}

// albumCalc 是一张专辑在一次任务内的共享计算结果：本地曲目、槽位表、
// 是否「完美对上」。下载/重下歌词时每首曲目都会问一次 SlotForTrack +
// AlbumPerfect，以前每次都把整库记录深拷贝一遍、再对整张专辑重跑
// TrackSlotMap，6000 首的库是 O(N²)。这里按键缓存，同一专辑只算一次。
type albumCalc struct {
	meta    AlbumMeta
	tracks  []model.Track
	slotMap map[string]*Slot
	perfect bool
}

var (
	albumCalcMu  sync.Mutex
	albumCalcGen uint64
	albumCalcMap = map[string]*albumCalc{}
	// 同键并发只算一次：多个歌词任务同时处理同一专辑时，等待者复用首个结果。
	albumCalcFlys = map[string]*albumCalcFlight{}
)

type albumCalcFlight struct {
	done chan struct{}
	c    *albumCalc
	gen  uint64
}

// albumCalcFor 取（或首次计算）某专辑的共享结果。键含专辑 id、平台版本
// id/source 与曲库版本号：写库（保存歌词会改 lyric_path）后版本号变化，
// 缓存自然失效，不会拿到旧曲目。同一代次内并发请求按 singleflight 合并。
func albumCalcFor(albumID string, albumMeta map[string]model.Album) *albumCalc {
	if albumID == "" {
		return nil
	}
	for {
		m := AlbumMetaFor(albumMeta, albumID)
		key := albumID + "\x00" + m.ID + "\x00" + m.Source +
			"\x00" + strconv.Itoa(len(m.Songs)) + "\x00" + strconv.Itoa(len(m.SongsMeta))
		gen := store.DataVersion()
		albumCalcMu.Lock()
		if albumCalcGen != gen {
			albumCalcMap = map[string]*albumCalc{}
			albumCalcFlys = map[string]*albumCalcFlight{}
			albumCalcGen = gen
		}
		if c, ok := albumCalcMap[key]; ok {
			albumCalcMu.Unlock()
			return c
		}
		if fly, ok := albumCalcFlys[key]; ok {
			albumCalcMu.Unlock()
			<-fly.done
			if fly.c != nil && fly.gen == store.DataVersion() {
				return fly.c
			}
			// 等待期间曲库写版本已变化：按新代次重算，不能复用旧曲目快照。
			continue
		}
		fly := &albumCalcFlight{done: make(chan struct{}), gen: gen}
		albumCalcFlys[key] = fly
		albumCalcMu.Unlock()

		c := computeAlbumCalc(albumID, m)

		albumCalcMu.Lock()
		if albumCalcGen == gen && store.DataVersion() == gen {
			albumCalcMap[key] = c
			fly.c = c
		}
		if albumCalcFlys[key] == fly {
			delete(albumCalcFlys, key)
		}
		close(fly.done)
		albumCalcMu.Unlock()
		if fly.c != nil {
			return c
		}
	}
}

func computeAlbumCalc(albumID string, m AlbumMeta) *albumCalc {
	if len(m.SongsMeta) == 0 && m.ID != "" && m.Source != "" {
		if det := albumdetail.AlbumDetailFor(provider.NewRuntime(store.LoadConfigSnapshot()), m.Source, m.ID); det != nil && len(det.SongsMeta) > 0 {
			m.SongsMeta = det.SongsMeta
		}
	}
	var tracks []model.Track
	if trackList != nil {
		// 测试/上游未注入回调时按「没有本地曲目」处理，不能在这里 panic。
		tracks = AlbumTracks(albumID)
	}
	c := &albumCalc{meta: m, tracks: tracks}
	if len(m.SongsMeta) > 0 && TrackSlotMap != nil {
		c.slotMap, _ = TrackSlotMap(c.tracks, m)
	}
	if len(m.Songs) > 0 && len(m.SongsMeta) > 0 && metaTrusted(m) &&
		len(c.tracks) > 0 && len(c.tracks) == len(m.Songs) {
		c.perfect = len(c.slotMap) == len(c.tracks)
	}
	return c
}

func AlbumMetaFor(albumMeta map[string]model.Album, albumID string) AlbumMeta {
	if albumMeta == nil || albumID == "" {
		return AlbumMeta{}
	}
	a, ok := albumMeta[albumID]
	if !ok {
		return AlbumMeta{}
	}
	return albumMetaFromAlbum(a)
}

func metaTrusted(m AlbumMeta) bool {
	if len(m.Songs) == 0 {
		return false
	}
	if m.Manual {
		return true
	}
	return m.State == "auto" || m.State == "auto_version"
}

// SlotForTrack 给单曲拿到它在平台曲目表里的槽位（{no,title,song_id,duration}），没有就 nil。
func SlotForTrack(track model.Track, albumMeta map[string]model.Album) *Slot {
	aid := track.AlbumID
	if aid == "" {
		return nil
	}
	c := albumCalcFor(aid, albumMeta)
	if c == nil || !metaTrusted(c.meta) || len(c.meta.SongsMeta) == 0 {
		return nil
	}
	return c.slotMap[track.ID]
}

// AlbumPerfect 专辑版本与本地曲目一一对上（数量相同、每首都定位到平台单曲）。
func AlbumPerfect(track model.Track, albumMeta map[string]model.Album) bool {
	aid := track.AlbumID
	if aid == "" {
		return false
	}
	c := albumCalcFor(aid, albumMeta)
	return c != nil && c.perfect
}

func pickLog(logf func(string, string)) func(string, string) {
	if logf == nil {
		return noopLog
	}
	return logf
}

// picker 是一次选词执行的入参与阈值：track/cfg/emit 之外只有四个判定参数。
type picker struct {
	track     model.Track
	cfg       *provider.Runtime
	albumMeta map[string]model.Album
	emit      func(string, string)
	minScore  int
	topN      int
	limitPer  int
	trusted   bool
}

// PickLyric 等价 choose.pick。
func PickLyric(track model.Track, cfg *provider.Runtime, slot *Slot, albumMeta map[string]model.Album,
	logf func(string, string), limitPer, topN int, trusted bool) *PickResult {
	p := newPicker(track, cfg, albumMeta, logf, limitPer, topN, trusted)
	var res *PickResult
	// 1) 平台曲目表精确到单曲 id：有 id 就以这份歌词为准，不再按歌名换源
	if slot != nil && slot.SongID != "" {
		res = p.direct(slot)
	} else {
		// 2) 多源检索（3) 兜底说明见 search）
		res = p.search()
	}
	if res != nil {
		res.Trans = res.Cand.Trans
	}
	return res
}

func newPicker(track model.Track, cfg *provider.Runtime, albumMeta map[string]model.Album, logf func(string, string), limitPer, topN int, trusted bool) *picker {
	if limitPer <= 0 {
		limitPer = 3
	}
	if topN <= 0 {
		topN = 4
	}
	p := &picker{track: track, cfg: cfg, albumMeta: albumMeta,
		emit: pickLog(logf), topN: topN, limitPer: limitPer, trusted: trusted}
	// 即使专辑版本 trusted，落到按歌名检索的槽位（没有 song_id）仍必须卡
	// 最低匹配分，不能因为 trusted 就接受任意低分候选。
	p.minScore = cfg.MinMatchScore()
	if p.minScore <= 0 {
		p.minScore = 65
	}
	return p
}

// direct 按槽位 song_id 直取歌词，再判断能否覆盖本地音频。
func (p *picker) direct(slot *Slot) *PickResult {
	direct := p.directCand(slot)
	dtext, derr := provider.EnsureLyricEx(p.cfg, &direct)
	if dtext == "" {
		if derr != nil {
			p.emit("warn", fmt.Sprintf("平台取歌词失败（网络/风控，可重试）：%s → 第 %d 首《%s》：%v",
				p.track.Name, slot.No, slot.Title, derr))
			return &PickResult{Cand: direct, How: "direct_error", Err: derr}
		}
		p.emit("warn", fmt.Sprintf("平台曲目表指向的单曲没有取到歌词，按规则不按歌名换源：%s → 第 %d 首《%s》",
			p.track.Name, slot.No, slot.Title))
		return nil
	}
	// 直取到的是平台曲目，但要判断它能不能覆盖本地这首音频：
	// 本地是剪辑版/加长版时，平台时长会把覆盖率算错，导致合格歌词被
	// 误判成“覆盖不足”并降级到按歌名搜索。优先用本地音频时长。
	q := AnalyzeDirectLyric(dtext, p.track, direct.Duration)
	return p.judgeDirect(direct, dtext, slot, q)
}

// directCand 组装直取候选：来源取专辑版本的 source，缺失时回落到注册表里的主专辑平台。
func (p *picker) directCand(slot *Slot) Candidate {
	m := AlbumMetaFor(p.albumMeta, p.track.AlbumID)
	src := m.Source
	if src == "" {
		src = provider.PrimaryAlbumLabel()
	}
	return Candidate{Source: src, ID: slot.SongID, Title: slot.Title, Duration: slot.Duration}
}

// judgeDirect 按「可信+可用 / 可用 / 末行远超 / 覆盖偏低 / 无时间轴」分档。
func (p *picker) judgeDirect(direct Candidate, dtext string, slot *Slot, q Quality) *PickResult {
	// trusted 只是专辑版本可信，不代表候选歌词有时间轴；没时间轴的文本
	// 不能按 95 分直接选中，否则保存时必然失败/只能退化成纯音乐。
	if p.trusted && q.Sync && core.TimelineOK(q) {
		direct.Text = dtext
		p.emit("info", fmt.Sprintf("专辑已完美对上版本，按平台第 %d 首直取（%d 行，覆盖 %.0f%%，不再看匹配度）",
			slot.No, q.Lines, q.Coverage*100))
		return &PickResult{Cand: direct, Text: dtext, Quality: q, Score: 95, How: "album_perfect"}
	}
	if q.Sync && core.TimelineOK(q) {
		direct.Text = dtext
		p.emit("info", fmt.Sprintf("按平台曲目表直取：%s → 第 %d 首《%s》（%d 行，覆盖 %.0f%%）",
			p.track.Name, slot.No, slot.Title, q.Lines, q.Coverage*100))
		return &PickResult{Cand: direct, Text: dtext, Quality: q, Score: 95, How: "direct"}
	}
	if q.Sync && q.Duration > 0 && q.Last > q.Duration+60 {
		// 末行远超本地音频：这是串烧/错版本的典型特征，不能当「覆盖偏低」
		// 保留下来——那种情况覆盖率反而最高，最容易被误判成合格。
		p.emit("warn", fmt.Sprintf("平台槽位歌词末行 %.0fs 远超本地音频 %.0fs，按规则不采用：%s → 第 %d 首《%s》",
			q.Last, q.Duration, p.track.Name, slot.No, slot.Title))
		return nil
	}
	if q.Sync {
		// 只有一两行，或时长已知却几乎不覆盖时长，不像是「覆盖偏低的好歌词」，
		// 更像占位/残留时间轴；不能打 90 分当待确认直取。
		// 3–4 行的短曲/儿歌是正常歌词，不能按行数误拒；时长未知时覆盖率为 0
		// 也不能当作「覆盖率过低」，否则缺时长的曲目会全部被拒。
		tooFew := q.Lines < 3
		tooLowCoverage := q.Duration > 0 && q.Coverage < 0.05
		if tooFew || tooLowCoverage {
			p.emit("warn", fmt.Sprintf("平台槽位歌词行数过少或覆盖率过低，按规则不采用：%s → 第 %d 首《%s》（%d 行，覆盖 %.0f%%）",
				p.track.Name, slot.No, slot.Title, q.Lines, q.Coverage*100))
			return nil
		}
		// 有平台 id 就信这份歌词。覆盖偏低也不搜歌名换源，只标记待确认。
		direct.Text = dtext
		p.emit("warn", fmt.Sprintf("平台槽位歌词覆盖偏低，保留直取并标记待确认：%s（%d 行，覆盖 %.0f%%，空白 %.0fs）",
			p.track.Name, q.Lines, q.Coverage*100, q.TailGap))
		return &PickResult{Cand: direct, Text: dtext, Quality: q, Score: 90, How: "direct_lowcov"}
	}
	p.emit("warn", fmt.Sprintf("平台槽位歌词没有可用时间轴，按规则不按歌名换源：%s → 第 %d 首《%s》",
		p.track.Name, slot.No, slot.Title))
	return nil
}

// search 多源检索：先按时间轴排序，取第一个「能铺满且够分」的候选。
func (p *picker) search() *PickResult {
	cands := provider.SearchAll(p.track, p.cfg, p.limitPer)
	syncCands := make([]Candidate, 0, len(cands))
	for _, c := range cands {
		if c.HasSync {
			syncCands = append(syncCands, c)
		}
	}
	var enriched []Enriched
	if len(syncCands) > 0 {
		enriched = core.EnrichCandidates(p.track.Meta(), syncCands, p.topN, func(c *Candidate) string { return provider.EnsureLyric(p.cfg, c) })
		var lowcov []Enriched
		ranked := rankEnriched(enriched)
		for i := range ranked {
			r := ranked[i]
			if !r.Quality.Sync || r.FinalScore < float64(p.minScore) {
				continue
			}
			if !core.TimelineOK(r.Quality) {
				lowcov = append(lowcov, r)
				continue
			}
			r.Cand.Text = r.Text
			return &PickResult{Cand: r.Cand, Text: r.Text, Quality: r.Quality,
				Score: r.FinalScore, How: "search"}
		}
		if len(lowcov) > 0 {
			if res := p.bestLowcov(lowcov); res != nil {
				return res
			}
			p.reportLowcov(lowcov)
		}
	}
	// 3) 无平台 id 时才按歌名检索择优；有 id 的情况已在上面直接返回
	top := 0.0
	for _, e := range enriched {
		if e.FinalScore > top {
			top = e.FinalScore
		}
	}
	p.emit("warn", fmt.Sprintf("未找到可信匹配：%s（最高 %.0f 分且时间轴覆盖不足）", p.track.Name, top))
	return nil
}

// rankEnriched 时间轴能铺满的排前面，同档按最终分降序。
func rankEnriched(enriched []Enriched) []Enriched {
	ranked := make([]Enriched, len(enriched))
	copy(ranked, enriched)
	sort.SliceStable(ranked, func(i, j int) bool {
		oi, oj := 0, 0
		if core.TimelineOK(ranked[i].Quality) {
			oi = 1
		}
		if core.TimelineOK(ranked[j].Quality) {
			oj = 1
		}
		if oi != oj {
			return oi > oj
		}
		return ranked[i].FinalScore > ranked[j].FinalScore
	})
	return ranked
}

// bestLowcov 专辑版本可信时采用覆盖偏低但最贴合的候选；不可信返回 nil。
func (p *picker) bestLowcov(lowcov []Enriched) *PickResult {
	if !p.trusted {
		return nil
	}
	best := lowcov[0]
	best.Cand.Text = best.Text
	p.emit("info", "专辑已完美对上版本，采用覆盖偏低但最贴合的候选："+p.track.Name)
	return &PickResult{Cand: best.Cand, Text: best.Text, Quality: best.Quality,
		Score: best.FinalScore, How: "album_perfect_lowcov"}
}

// reportLowcov 把前三条覆盖偏低的候选写进一条告警日志。
func (p *picker) reportLowcov(lowcov []Enriched) {
	parts := ""
	for i, b := range lowcov {
		if i >= 3 {
			break
		}
		if parts != "" {
			parts += "；"
		}
		parts += fmt.Sprintf("%s 覆盖 %.0f%%/空白 %.0fs", b.Cand.Source,
			b.Quality.Coverage*100, b.Quality.TailGap)
	}
	p.emit("warn", fmt.Sprintf("候选时间轴覆盖都偏低：%s（%s）", p.track.Name, parts))
}

// AnalyzeDirectLyric 用本地音频时长评估槽位直取的歌词覆盖度。
// 平台曲目时长只适合评估平台那一版；本地是剪辑版/加长版时，用它会误判 TimelineOK。
// 本地时长缺失（0）时才退回平台时长。
func AnalyzeDirectLyric(text string, track model.Track, platformDuration float64) Quality {
	duration := track.Duration
	if duration <= 0 {
		duration = platformDuration
	}
	return core.AnalyzeLyric(text, track.Meta(), duration)
}

// ChooseForTrack 组装槽位 + trusted 后调用 PickLyric（下载/重下都走这里）。
func ChooseForTrack(rec model.Track, cfg *provider.Runtime, logf func(string, string)) *PickResult {
	var albumMeta map[string]model.Album
	if loadAlbumMeta != nil {
		albumMeta = loadAlbumMeta()
	}
	slot := SlotForTrack(rec, albumMeta)
	trusted := slot != nil && AlbumPerfect(rec, albumMeta)
	return PickLyric(rec, cfg, slot, albumMeta, logf, 3, 4, trusted)
}
