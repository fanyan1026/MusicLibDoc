package jobs

// 专辑下载预览：只读生成「本地歌词 vs 平台候选」的差异，不写盘。
// 前端用它做整张一次确认：缺歌词的直接列出，已有歌词的默认保留，勾选后才覆盖。

import (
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
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 预览缓存：整张专辑预览要逐首检索平台歌词，同主机限流下 20–50 首会拖到
// 十几秒，容易顶到反代超时。用户「打开预览→确认→再打开」是常见路径，
// 第二次必须直接命中。键含数据版本与平台开关，库或设置变了自动失效。
const previewCacheTTL = 5 * time.Minute

var previewCache = struct {
	sync.Mutex
	m map[string]previewCacheEntry
}{m: map[string]previewCacheEntry{}}

type previewCacheEntry struct {
	at  time.Time
	val core.Obj
}

func previewCacheKey(albumID string, forceAll bool, cfg core.Obj) string {
	// 平台开关快照按注册表拼：新增平台时缓存键自动把它算进去，避免「关了平台
	// 却还命中旧预览」这种只有加平台后才暴露的问题。
	var b strings.Builder
	fmt.Fprintf(&b, "%s|%t|%d", albumID, forceAll, store.DataVersion())
	for _, s := range provider.Sources() {
		fmt.Fprintf(&b, "|%s=%t", s.Name, s.On != nil && cfg != nil && s.On(cfg))
	}
	return b.String()
}

func previewCacheGet(key string) (core.Obj, bool) {
	previewCache.Lock()
	defer previewCache.Unlock()
	e, ok := previewCache.m[key]
	if !ok || time.Since(e.at) > previewCacheTTL {
		if ok {
			delete(previewCache.m, key)
		}
		return nil, false
	}
	return core.CloneObj(e.val), true
}

func previewCachePut(key string, val core.Obj) {
	previewCache.Lock()
	defer previewCache.Unlock()
	// 顺手清掉过期项，避免专辑切换多了以后一直涨。
	for k, e := range previewCache.m {
		if time.Since(e.at) > previewCacheTTL {
			delete(previewCache.m, k)
		}
	}
	previewCache.m[key] = previewCacheEntry{at: time.Now(), val: core.CloneObj(val)}
}

// previewAlbumDownloadWithRepo 生成整张专辑的下载差异预览。cfg 可携带带任务
// context 的配置：逐首检索平台歌词时绑定任务 ctx，取消任务能中断在途请求。
func previewAlbumDownloadWithRepo(cfg core.Obj, albumID string, forceAll bool, repo library.TrackRepository) (core.Obj, error) {
	if strings.TrimSpace(albumID) == "" {
		return nil, errors.New("缺少 album_id")
	}
	tracks := match.AlbumTracks(albumID)
	if len(tracks) == 0 {
		return nil, errors.New("专辑里没有曲目")
	}
	allMeta := albummeta.LoadAlbumMeta()
	meta := match.AlbumMetaFor(allMeta, albumID)
	cacheKey := previewCacheKey(albumID, forceAll, cfg)
	if v, ok := previewCacheGet(cacheKey); ok {
		v["cached"] = true
		return v, nil
	}
	base, matched := previewBase(albumID, tracks, meta)
	if !matched {
		base["message"] = "这张专辑还没有匹配平台专辑"
		return base, nil
	}
	items := previewItems(tracks, cfg, allMeta, meta, forceAll, repo)
	base["items"] = items
	base["counts"] = previewCounts(items)
	previewCachePut(cacheKey, base)
	return base, nil
}

// previewBase 组装专辑级展示字段；matched=false 时调用方只返回提示。
func previewBase(albumID string, tracks []core.Obj, meta core.Obj) (core.Obj, bool) {
	songs := core.AsList(meta["songs"])
	state := core.Str(meta["state"])
	matched := len(songs) > 0 && state != "none" && state != "review"
	first := tracks[0]
	albumName := core.Str(meta["name"])
	if albumName == "" {
		albumName = core.Str(first["album_name"])
	}
	if albumName == "" {
		albumName = core.Str(first["album"])
	}
	artist := core.Str(first["artist"])
	if artist == "" {
		artist = core.Str(first["album_artist"])
	}
	base := core.Obj{
		"ok": true, "album_id": albumID, "album_name": albumName, "artist": artist,
		"matched": matched, "state": state, "tracks": len(tracks),
	}
	if matched {
		base["platform"] = core.Obj{
			"source": core.Str(meta["source"]), "id": core.Str(meta["id"]), "name": core.Str(meta["name"]),
			"songs_total": len(songs), "manual": meta["manual"] == true,
		}
	}
	return base, matched
}

// previewItems 并发生成逐曲预览；每首独立 recover，单首失败不影响整张专辑。
func previewItems(tracks []core.Obj, cfg core.Obj, allMeta, meta core.Obj, forceAll bool, repo library.TrackRepository) []core.Obj {
	items := make([]core.Obj, len(tracks))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i := range tracks {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			defer store.RecoverLog("整理预览", nil)
			items[i] = previewOneTrackWithRepo(tracks[i], cfg, allMeta, meta, forceAll, repo)
		}(i)
	}
	wg.Wait()
	return items
}

func previewCounts(items []core.Obj) core.Obj {
	counts := core.Obj{"total": len(items), "missing": 0, "download": 0, "cover": 0,
		"skip": 0, "similar_skip": 0, "locked": 0, "no_candidate": 0}
	for _, it := range items {
		if core.Str(it["status"]) == "missing" {
			counts["missing"] = core.NumOr(counts["missing"], 0) + 1
		}
		switch core.Str(it["action"]) {
		case "download":
			counts["download"] = core.NumOr(counts["download"], 0) + 1
		case "cover":
			counts["cover"] = core.NumOr(counts["cover"], 0) + 1
		case "skip":
			counts["skip"] = core.NumOr(counts["skip"], 0) + 1
			if it["diff"] != nil {
				counts["similar_skip"] = core.NumOr(counts["similar_skip"], 0) + 1
			}
		case "locked":
			counts["locked"] = core.NumOr(counts["locked"], 0) + 1
		case "no_candidate", "no_slot":
			counts["no_candidate"] = core.NumOr(counts["no_candidate"], 0) + 1
		}
	}
	return counts
}

func PreviewLocalLyric(track core.Obj, repo library.TrackRepository) string {
	// 预览必须读完整 .lrc：readVerifyBody 会剥掉时间轴和元数据，只适合正文核对。
	p := core.Str(track["lrc_path"])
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
	item     core.Obj
	track    core.Obj
	forceAll bool
	repo     library.TrackRepository
	hasLrc   bool
	locked   bool
	local    string
	localQ   core.Quality
	lines    int
}

func previewOneTrackWithRepo(track core.Obj, cfg core.Obj, allMeta, albumMeta core.Obj, forceAll bool, repo library.TrackRepository) core.Obj {
	pv := newTrackPreview(track, forceAll, repo)
	if b, _ := track["instrumental"].(bool); b {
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
func newTrackPreview(track core.Obj, forceAll bool, repo library.TrackRepository) *trackPreview {
	name := core.Str(track["name"])
	if name == "" {
		name = core.Str(track["title"])
	}
	return &trackPreview{
		track: track, forceAll: forceAll, repo: repo,
		item: core.Obj{"id": core.Str(track["id"]), "name": name, "path": core.Str(track["path"]),
			"lrc_path": core.Str(track["lrc_path"]), "status": "missing", "action": "no_slot",
			"reason": "平台曲目表没有对应槽位", "reason_code": "album_slot_missing"},
	}
}

// mark 覆盖结论；code 为空时保留默认 reason_code。
func (pv *trackPreview) mark(status, action, reason, code string) {
	pv.item["status"] = status
	pv.item["action"] = action
	pv.item["reason"] = reason
	if code != "" {
		pv.item["reason_code"] = code
	}
}

func (pv *trackPreview) markLocked() {
	pv.mark("locked", "locked", "人工已确认或手动标记，默认锁定", "")
}

// scanLocal 读本地歌词并算覆盖率；锁定时状态直接定成 locked。
func (pv *trackPreview) scanLocal() {
	pv.hasLrc = core.Str(pv.track["lrc_path"]) != ""
	if pv.hasLrc {
		pv.item["status"] = "existing"
		pv.local = PreviewLocalLyric(pv.track, pv.repo)
	}
	pv.locked = fix.LyricLocked(pv.track)
	if pv.hasLrc {
		// 传真实时长：覆盖率/时间轴判定直接决定 closeEnough 与 upgradeAxis。
		pv.localQ = core.AnalyzeLyric(pv.local, pv.track, core.NumOr(pv.track["duration"], 0))
		pv.lines = LyricLineCount(pv.local)
	}
	pv.item["local"] = core.Obj{"text": pv.local, "lines": pv.lines,
		"coverage": core.RoundN(pv.localQ.Coverage, 2), "sync": pv.localQ.Sync}
}

// decide 用平台候选定稿：无本地歌词直接下载；有则算差异再决定跳过/覆盖。
func (pv *trackPreview) decide(pr *match.PickResult) {
	pv.item["candidate"] = core.Obj{"source": pr.Cand.Source, "id": pr.Cand.ID, "title": pr.Cand.Title,
		"score": core.Round1(pr.Score), "quality": core.Round1(pr.Quality.Score),
		"how": pr.How, "lines": pr.Quality.Lines,
		"coverage": core.RoundN(pr.Quality.Coverage, 2), "text": pr.Text}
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
	pv.item["diff"] = core.Obj{"sim": core.RoundN(sim, 3), "line_delta": lineDelta,
		"coverage_before": core.RoundN(pv.localQ.Coverage, 2),
		"coverage_after":  core.RoundN(pr.Quality.Coverage, 2), "identical": identical,
		"close": closeEnough, "upgrade": upgradeAxis, "no_timeline": noTimeline,
		"cand_lines": candLines}
	pv.item["status"] = "existing"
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
