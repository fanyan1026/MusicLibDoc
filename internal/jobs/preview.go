package jobs

// 专辑下载预览：只读生成「本地歌词 vs 平台候选」的差异，不写盘。
// 前端用它做整张一次确认：缺歌词的直接列出，已有歌词的默认保留，勾选后才覆盖。

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/match"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 预览缓存：整张专辑预览要逐首检索平台歌词，同主机限流下 20–50 首会拖到
// 十几秒，容易顶到反代超时。用户「打开预览→确认→再打开」是常见路径，
// 第二次必须直接命中。键含数据版本与平台开关，库或设置变了自动失效。
const (
	previewCacheTTL           = 5 * time.Minute
	previewCachePruneInterval = time.Minute
	previewCacheMaxEntries    = 512
)

type albumPreview struct {
	OK        bool                `json:"ok"`
	Cached    bool                `json:"cached,omitempty"`
	AlbumID   string              `json:"album_id"`
	AlbumName string              `json:"album_name"`
	Artist    string              `json:"artist"`
	Matched   bool                `json:"matched"`
	State     string              `json:"state"`
	Tracks    int                 `json:"tracks"`
	Platform  *previewPlatform    `json:"platform,omitempty"`
	Message   string              `json:"message,omitempty"`
	Items     []trackPreviewItem  `json:"items,omitempty"`
	Counts    *albumPreviewCounts `json:"counts,omitempty"`
}

type previewPlatform struct {
	Source     string `json:"source"`
	ID         string `json:"id"`
	Name       string `json:"name"`
	SongsTotal int    `json:"songs_total"`
	Manual     bool   `json:"manual"`
}

type albumPreviewCounts struct {
	Total       int `json:"total"`
	Missing     int `json:"missing"`
	Download    int `json:"download"`
	Cover       int `json:"cover"`
	Skip        int `json:"skip"`
	SimilarSkip int `json:"similar_skip"`
	Locked      int `json:"locked"`
	NoCandidate int `json:"no_candidate"`
}

type trackPreviewItem struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Path       string            `json:"path"`
	LrcPath    string            `json:"lrc_path"`
	Status     string            `json:"status"`
	Action     string            `json:"action"`
	Reason     string            `json:"reason"`
	ReasonCode string            `json:"reason_code"`
	Local      *previewLocal     `json:"local,omitempty"`
	Candidate  *previewCandidate `json:"candidate,omitempty"`
	Diff       *previewDiff      `json:"diff,omitempty"`
}

type previewLocal struct {
	Text     string  `json:"text"`
	Lines    int     `json:"lines"`
	Coverage float64 `json:"coverage"`
	Sync     bool    `json:"sync"`
}

type previewCandidate struct {
	Source   string  `json:"source"`
	ID       string  `json:"id"`
	Title    string  `json:"title"`
	Score    float64 `json:"score"`
	Quality  float64 `json:"quality"`
	How      string  `json:"how"`
	Lines    int     `json:"lines"`
	Coverage float64 `json:"coverage"`
	Text     string  `json:"text"`
}

type previewDiff struct {
	Sim            float64 `json:"sim"`
	LineDelta      int     `json:"line_delta"`
	CoverageBefore float64 `json:"coverage_before"`
	CoverageAfter  float64 `json:"coverage_after"`
	Identical      bool    `json:"identical"`
	Close          bool    `json:"close"`
	Upgrade        bool    `json:"upgrade"`
	NoTimeline     bool    `json:"no_timeline"`
	CandLines      int     `json:"cand_lines"`
}

func (p albumPreview) clone() albumPreview {
	out := p
	if p.Platform != nil {
		v := *p.Platform
		out.Platform = &v
	}
	if p.Counts != nil {
		v := *p.Counts
		out.Counts = &v
	}
	if p.Items != nil {
		out.Items = make([]trackPreviewItem, len(p.Items))
		for i, item := range p.Items {
			out.Items[i] = item.clone()
		}
	}
	return out
}

func (item trackPreviewItem) clone() trackPreviewItem {
	out := item
	if item.Local != nil {
		v := *item.Local
		out.Local = &v
	}
	if item.Candidate != nil {
		v := *item.Candidate
		out.Candidate = &v
	}
	if item.Diff != nil {
		v := *item.Diff
		out.Diff = &v
	}
	return out
}

var previewCache = struct {
	sync.Mutex
	m         map[string]previewCacheEntry
	lastPrune time.Time
}{m: map[string]previewCacheEntry{}}

type previewCacheEntry struct {
	at  time.Time
	val albumPreview
}

func previewCacheKey(albumID string, forceAll bool, cfg *provider.Runtime) string {
	// 平台开关快照按注册表拼：新增平台时缓存键自动把它算进去，避免「关了平台
	// 却还命中旧预览」这种只有加平台后才暴露的问题。
	var b strings.Builder
	fmt.Fprintf(&b, "%s|%t|%d", albumID, forceAll, store.DataVersion())
	for _, s := range provider.Sources() {
		fmt.Fprintf(&b, "|%s=%t", s.Name, s.On != nil && cfg != nil && s.On(cfg))
	}
	return b.String()
}

func previewCacheGet(key string) (albumPreview, bool) {
	previewCache.Lock()
	defer previewCache.Unlock()
	e, ok := previewCache.m[key]
	if !ok || time.Since(e.at) > previewCacheTTL {
		if ok {
			delete(previewCache.m, key)
		}
		return albumPreview{}, false
	}
	return e.val.clone(), true
}

func previewCachePut(key string, val albumPreview) {
	now := time.Now()
	previewCache.Lock()
	defer previewCache.Unlock()
	previewCache.m[key] = previewCacheEntry{at: now, val: val.clone()}
	// 过期项按时间窗口批量清，不再每次写入都遍历整张表；超过上限时先清过期，
	// 若仍是大量活跃条目则整表退回新条目，保证内存和单次写入开销都有上界。
	if now.Sub(previewCache.lastPrune) >= previewCachePruneInterval || len(previewCache.m) > previewCacheMaxEntries {
		for k, e := range previewCache.m {
			if now.Sub(e.at) > previewCacheTTL {
				delete(previewCache.m, k)
			}
		}
		previewCache.lastPrune = now
	}
	if len(previewCache.m) > previewCacheMaxEntries {
		previewCache.m = map[string]previewCacheEntry{key: previewCache.m[key]}
	}
}

// previewSummary 把类型化预览结果转成任务快照使用的通用参数容器；
// JSON 字段名与旧 map 输出完全一致。
func previewSummary(p albumPreview) model.NoteParams {
	raw, err := json.Marshal(p)
	if err != nil {
		return model.NoteParams{"error": err.Error()}
	}
	var out model.NoteParams
	if err := json.Unmarshal(raw, &out); err != nil {
		return model.NoteParams{"error": err.Error()}
	}
	return out
}

// previewAlbumDownloadWithRepo 生成整张专辑的下载差异预览。cfg 可携带带任务
// context 的配置：逐首检索平台歌词时绑定任务 ctx，取消任务能中断在途请求。
func previewAlbumDownloadWithRepo(cfg *provider.Runtime, albumID string, forceAll bool, repo library.TrackRepository) (albumPreview, error) {
	if strings.TrimSpace(albumID) == "" {
		return albumPreview{}, errors.New("缺少 album_id")
	}
	tracks := match.AlbumTracks(albumID)
	if len(tracks) == 0 {
		return albumPreview{}, errors.New("专辑里没有曲目")
	}
	allMeta := albummeta.LoadAlbumMeta()
	meta := match.AlbumMetaFor(allMeta, albumID)
	cacheKey := previewCacheKey(albumID, forceAll, cfg)
	if v, ok := previewCacheGet(cacheKey); ok {
		v.Cached = true
		return v, nil
	}
	base, matched := previewBase(albumID, tracks, meta)
	if !matched {
		base.Message = "这张专辑还没有匹配平台专辑"
		return base, nil
	}
	items := previewItems(tracks, cfg, allMeta, meta, forceAll, repo)
	base.Items = items
	counts := previewCounts(items)
	base.Counts = &counts
	if previewCacheable(items, cfg) {
		previewCachePut(cacheKey, base)
	}
	return base, nil
}

// previewCacheable 只在预览完整且没有瞬时平台错误时写入缓存：网络/风控
// 失败或任务被取消时生成的 no_candidate 不能缓存，否则重开预览会继续
// 命中错误结果，用户无法重试。
func previewCacheable(items []trackPreviewItem, cfg *provider.Runtime) bool {
	if cfg != nil && cfg.Context().Err() != nil {
		return false
	}
	for _, it := range items {
		if it.ReasonCode == "platform_error" {
			return false
		}
	}
	return true
}

// previewBase 组装专辑级展示字段；matched=false 时调用方只返回提示。
func previewBase(albumID string, tracks []model.Track, meta match.AlbumMeta) (albumPreview, bool) {
	songs := meta.Songs
	state := meta.State
	matched := len(songs) > 0 && state != "none" && state != "review"
	first := tracks[0]
	albumName := meta.Name
	if albumName == "" {
		albumName = first.AlbumName
	}
	if albumName == "" {
		albumName = first.Album
	}
	artist := first.Artist
	if artist == "" {
		artist = first.AlbumArtist
	}
	base := albumPreview{
		OK: true, AlbumID: albumID, AlbumName: albumName, Artist: artist,
		Matched: matched, State: state, Tracks: len(tracks),
	}
	if matched {
		base.Platform = &previewPlatform{
			Source: meta.Source, ID: meta.ID,
			Name: meta.Name, SongsTotal: len(songs), Manual: meta.Manual,
		}
	}
	return base, matched
}

// previewItems 并发生成逐曲预览；每首独立 recover，单首失败不影响整张专辑。
func previewItems(tracks []model.Track, cfg *provider.Runtime, allMeta map[string]model.Album, meta match.AlbumMeta, forceAll bool, repo library.TrackRepository) []trackPreviewItem {
	items := make([]trackPreviewItem, len(tracks))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i := range tracks {
		sem <- struct{}{}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()
			defer store.RecoverLog("整理预览", nil)
			items[i] = previewOneTrackWithRepo(tracks[i], cfg, allMeta, meta, forceAll, repo)
		}(i)
	}
	wg.Wait()
	return items
}

func previewCounts(items []trackPreviewItem) albumPreviewCounts {
	counts := albumPreviewCounts{Total: len(items)}
	for _, it := range items {
		if it.Status == "missing" {
			counts.Missing++
		}
		switch it.Action {
		case "download":
			counts.Download++
		case "cover":
			counts.Cover++
		case "skip":
			counts.Skip++
			if it.Diff != nil {
				counts.SimilarSkip++
			}
		case "locked":
			counts.Locked++
		case "no_candidate", "no_slot":
			counts.NoCandidate++
		}
	}
	return counts
}

// PreviewLocalLyric 读取曲目已关联的本地歌词全文；路径不受曲库允许时返回空。
func PreviewLocalLyric(track model.Track, repo library.TrackRepository) string {
	// 预览必须读完整 .lrc：readVerifyBody 会剥掉时间轴和元数据，只适合正文核对。
	p := track.LrcPath
	if p == "" || !repo.LrcPathOK(track) {
		return ""
	}
	raw, err := core.ReadRaw(p)
	if err != nil {
		return ""
	}
	return core.DetectEncoding(raw).Text
}

// trackPreview 是单曲预览的状态：本地歌词、锁定状态与已算好的候选。
type trackPreview struct {
	item     trackPreviewItem
	track    model.Track
	forceAll bool
	repo     library.TrackRepository
	hasLrc   bool
	locked   bool
	local    string
	localQ   core.Quality
	lines    int
}

func previewOneTrackWithRepo(track model.Track, cfg *provider.Runtime, allMeta map[string]model.Album, albumMeta match.AlbumMeta, forceAll bool, repo library.TrackRepository) trackPreviewItem {
	pv := newTrackPreview(track, forceAll, repo)
	if track.Instrumental {
		pv.mark("instrumental", "instrumental", "纯音乐，跳过", "instrumental_skip")
		return pv.item
	}
	pv.scanLocal()
	if pv.locked {
		pv.markLocked()
	}
	slot := match.SlotForTrack(track, allMeta)
	if slot == nil {
		if pv.locked {
			return pv.item
		}
		pv.mark("missing", "no_slot", "平台曲目表没有对应槽位，不按歌名换源", "")
		return pv.item
	}
	pr := match.PickLyric(track, cfg, slot, allMeta, nil, 3, 4, match.AlbumPerfect(track, allMeta))
	if pr != nil && pr.Err != nil {
		if pv.locked {
			return pv.item
		}
		// 平台直取失败（网络/风控）与平台确实没有歌词不同：不能伪装成
		// no_candidate，也不能进入预览缓存，必须提示用户可以重试。
		pv.mark("missing", "no_candidate", "平台取歌词失败（网络或风控），可重试", "platform_error")
		return pv.item
	}
	if pr == nil || strings.TrimSpace(pr.Text) == "" {
		if pv.locked {
			return pv.item
		}
		pv.mark("missing", "no_candidate", "平台这首歌没有可用时间轴歌词", "")
		return pv.item
	}
	pv.decide(pr)
	return pv.item
}

// newTrackPreview 建基础条目：槽位缺失是默认结论，后面按实际情况覆盖。
func newTrackPreview(track model.Track, forceAll bool, repo library.TrackRepository) *trackPreview {
	name := track.Name
	if name == "" {
		name = track.Title
	}
	return &trackPreview{
		track: track, forceAll: forceAll, repo: repo,
		item: trackPreviewItem{ID: track.ID, Name: name, Path: track.Path,
			LrcPath: track.LrcPath, Status: "missing", Action: "no_slot",
			Reason: "平台曲目表没有对应槽位", ReasonCode: "album_slot_missing"},
	}
}

// mark 覆盖结论；code 为空时保留默认 reason_code。
func (pv *trackPreview) mark(status, action, reason, code string) {
	pv.item.Status = status
	pv.item.Action = action
	pv.item.Reason = reason
	if code != "" {
		pv.item.ReasonCode = code
	}
}

func (pv *trackPreview) markLocked() {
	pv.mark("locked", "locked", "人工已确认或手动标记，默认锁定", "")
}

// scanLocal 读本地歌词并算覆盖率；锁定时状态直接定成 locked。
func (pv *trackPreview) scanLocal() {
	pv.hasLrc = pv.track.LrcPath != ""
	if pv.hasLrc {
		pv.item.Status = "existing"
		pv.local = PreviewLocalLyric(pv.track, pv.repo)
	}
	pv.locked = fix.LyricLocked(&pv.track)
	if pv.hasLrc {
		// 传真实时长：覆盖率/时间轴判定直接决定 closeEnough 与 upgradeAxis。
		pv.localQ = core.AnalyzeLyric(pv.local, pv.track.Meta(), pv.track.Duration)
		pv.lines = LyricLineCount(pv.local)
	}
	pv.item.Local = &previewLocal{Text: pv.local, Lines: pv.lines,
		Coverage: core.RoundN(pv.localQ.Coverage, 2), Sync: pv.localQ.Sync}
}

// decide 用平台候选定稿：无本地歌词直接下载；有则算差异再决定跳过/覆盖。
func (pv *trackPreview) decide(pr *match.PickResult) {
	pv.item.Candidate = &previewCandidate{Source: pr.Cand.Source, ID: pr.Cand.ID, Title: pr.Cand.Title,
		Score: core.Round1(pr.Score), Quality: core.Round1(pr.Quality.Score),
		How: pr.How, Lines: pr.Quality.Lines,
		Coverage: core.RoundN(pr.Quality.Coverage, 2), Text: pr.Text}
	if !pv.hasLrc {
		pv.mark("missing", "download", "本地无歌词，将下载", "")
		return
	}
	sim := LyricSimilarity(pv.local, pr.Text)
	candLines := len(MatchScript(LyricCompareLines(pv.local), LyricCompareLines(pr.Text)))
	lineDelta := candLines - pv.lines
	identical := sim >= 0.995 && lineDelta == 0
	// 本地是纯文本时没有时间轴，平台有轴；即使正文一致，也值得换成平台版补轴。
	noTimeline := pv.localQ.Coverage <= 0.01
	upgradeAxis := noTimeline && pr.Quality.Coverage >= 0.30
	// 「差异不大」：正文相似、行数接近，且平台候选的时间轴覆盖不比本地差。
	// 满足就默认跳过；差异大才列出来让人确认覆盖。
	closeEnough := sim >= 0.90 && lineDelta >= -2 && lineDelta <= 2 &&
		pr.Quality.Coverage+0.03 >= pv.localQ.Coverage && !upgradeAxis
	pv.item.Diff = &previewDiff{Sim: core.RoundN(sim, 3), LineDelta: lineDelta,
		CoverageBefore: core.RoundN(pv.localQ.Coverage, 2),
		CoverageAfter:  core.RoundN(pr.Quality.Coverage, 2), Identical: identical,
		Close: closeEnough, Upgrade: upgradeAxis, NoTimeline: noTimeline,
		CandLines: candLines}
	pv.item.Status = "existing"
	if pv.locked {
		pv.markLocked()
		return
	}
	if pv.forceAll {
		pv.mark("existing", "cover", "重新下载整张，将覆盖本地歌词", "")
		return
	}
	if closeEnough {
		pv.mark("existing", "skip", "差异不大，保留本地歌词", "")
		return
	}
	if upgradeAxis && sim >= 0.90 {
		pv.mark("existing", "cover", "正文基本一致，本地歌词没有时间轴；可用平台版本补时间轴", "")
		return
	}
	pv.mark("existing", "cover", "差异较大，勾选后才覆盖", "")
}
