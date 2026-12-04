package jobs

// 专辑下载预览：只读生成「本地歌词 vs 平台候选」的差异，不写盘。
// 前端用它做整张一次确认：缺歌词的直接列出，已有歌词的默认保留，勾选后才覆盖。

import (
	"errors"
	"strings"
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/albummeta"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/fix"
	"github.com/fanyan1026/MusicLibDoc/internal/match"
)

// PreviewAlbumDownloadWithCfg 生成整张专辑的下载差异预览。cfg 可携带带任务
// context 的配置：逐首检索平台歌词时绑定任务 ctx，取消任务能中断在途请求。
func PreviewAlbumDownloadWithCfg(cfg core.Obj, albumID string, forceAll bool) (core.Obj, error) {
	if strings.TrimSpace(albumID) == "" {
		return nil, errors.New("缺少 album_id")
	}
	tracks := match.AlbumTracks(albumID)
	if len(tracks) == 0 {
		return nil, errors.New("专辑里没有曲目")
	}
	allMeta := albummeta.LoadAlbumMeta()
	meta := match.AlbumMetaFor(allMeta, albumID)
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
	artist := core.Str(first["album_artist"])
	if artist == "" {
		artist = core.Str(first["artist"])
	}
	base := core.Obj{
		"ok": true, "album_id": albumID, "album_name": albumName, "artist": artist,
		"matched": matched, "state": state, "tracks": len(tracks),
	}
	if !matched {
		base["message"] = "这张专辑还没有匹配平台专辑"
		return base, nil
	}
	base["platform"] = core.Obj{
		"source": core.Str(meta["source"]), "id": core.Str(meta["id"]), "name": core.Str(meta["name"]),
		"songs_total": len(songs), "manual": meta["manual"] == true,
	}

	items := make([]core.Obj, len(tracks))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i := range tracks {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			items[i] = previewOneTrack(tracks[i], cfg, allMeta, meta, forceAll)
		}(i)
	}
	wg.Wait()

	counts := core.Obj{"total": len(items), "missing": 0, "download": 0, "cover": 0,
		"skip": 0, "similar_skip": 0, "locked": 0, "no_candidate": 0}
	for _, it := range items {
		switch core.Str(it["status"]) {
		case "missing":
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
	base["items"] = items
	base["counts"] = counts
	return base, nil
}

func PreviewLocalLyric(track core.Obj) string {
	// 预览必须读完整 .lrc：readVerifyBody 会剥掉时间轴和元数据，只适合正文核对。
	p := core.Str(track["lrc_path"])
	if p == "" || !TrackLrcPathOK(track) {
		return ""
	}
	raw, err := core.ReadRaw(p)
	if err != nil {
		return ""
	}
	return core.DetectEncoding(raw).Text
}

func previewOneTrack(track core.Obj, cfg core.Obj, allMeta, albumMeta core.Obj, forceAll bool) core.Obj {
	id := core.Str(track["id"])
	name := core.Str(track["name"])
	if name == "" {
		name = core.Str(track["title"])
	}
	item := core.Obj{"id": id, "name": name, "path": core.Str(track["path"]),
		"lrc_path": core.Str(track["lrc_path"]), "status": "missing", "action": "no_slot",
		"reason": "平台曲目表没有对应槽位"}
	if b, _ := track["instrumental"].(bool); b {
		item["status"] = "instrumental"
		item["action"] = "instrumental"
		item["reason"] = "纯音乐，跳过"
		return item
	}
	hasLrc := core.Str(track["lrc_path"]) != ""
	local := ""
	if hasLrc {
		item["status"] = "existing"
		local = PreviewLocalLyric(track)
	}
	locked := fix.LyricLocked(track)
	if hasLrc && locked {
		item["status"] = "locked"
		item["action"] = "locked"
		item["reason"] = "人工已确认或手动标记，默认锁定"
	}

	localQ := core.Quality{}
	localLines := 0
	if hasLrc {
		localQ = core.AnalyzeLyric(local, track, 0)
		localLines = LyricLineCount(local)
	}
	item["local"] = core.Obj{"text": local, "lines": localLines,
		"coverage": core.RoundN(localQ.Coverage, 2), "sync": localQ.Sync}

	item["status"] = "missing"
	if hasLrc {
		item["status"] = "existing"
	}
	slot := match.SlotForTrack(track, allMeta)
	if slot == nil {
		if locked {
			item["status"] = "locked"
			item["action"] = "locked"
			item["reason"] = "人工已确认或手动标记，默认锁定"
			return item
		}
		item["action"] = "no_slot"
		item["reason"] = "平台曲目表没有对应槽位，不按歌名换源"
		return item
	}
	pr := match.PickLyric(track, cfg, slot, allMeta, nil, 3, 4, match.AlbumPerfect(track, allMeta))
	if pr == nil || strings.TrimSpace(pr.Text) == "" {
		if locked {
			item["status"] = "locked"
			item["action"] = "locked"
			item["reason"] = "人工已确认或手动标记，默认锁定"
			return item
		}
		item["action"] = "no_candidate"
		item["reason"] = "平台这首歌没有可用时间轴歌词"
		return item
	}

	cand := core.Obj{"source": pr.Cand.Source, "id": pr.Cand.ID, "title": pr.Cand.Title,
		"score": core.Round1(pr.Score), "quality": core.Round1(pr.Quality.Score),
		"how": pr.How, "lines": pr.Quality.Lines,
		"coverage": core.RoundN(pr.Quality.Coverage, 2), "text": pr.Text}
	item["candidate"] = cand

	if !hasLrc {
		item["status"] = "missing"
		item["action"] = "download"
		item["reason"] = "本地无歌词，将下载"
		return item
	}

	sim := LyricSimilarity(local, pr.Text)
	candLines := len(MatchScript(LyricCompareLines(local), LyricCompareLines(pr.Text)))
	lineDelta := candLines - localLines
	identical := sim >= 0.995 && lineDelta == 0
	// 本地是纯文本时没有时间轴，平台有轴；即使正文一致，也值得换成平台版补轴。
	noTimeline := localQ.Coverage <= 0.01
	upgradeAxis := noTimeline && pr.Quality.Coverage >= 0.30
	// 「差异不大」：正文相似、行数接近，且平台候选的时间轴覆盖不比本地差。
	// 满足就默认跳过；差异大才列出来让人确认覆盖。
	closeEnough := sim >= 0.90 && lineDelta >= -2 && lineDelta <= 2 &&
		pr.Quality.Coverage+0.03 >= localQ.Coverage && !upgradeAxis
	item["diff"] = core.Obj{"sim": core.RoundN(sim, 3), "line_delta": lineDelta,
		"coverage_before": core.RoundN(localQ.Coverage, 2),
		"coverage_after":  core.RoundN(pr.Quality.Coverage, 2), "identical": identical,
		"close": closeEnough, "upgrade": upgradeAxis, "no_timeline": noTimeline,
		"cand_lines": candLines}
	item["status"] = "existing"
	if locked {
		item["action"] = "locked"
		item["reason"] = "人工已确认或手动标记，默认锁定"
	} else if forceAll {
		item["action"] = "cover"
		item["reason"] = "重新下载整张，将覆盖本地歌词"
	} else if closeEnough {
		item["action"] = "skip"
		item["reason"] = "差异不大，保留本地歌词"
	} else {
		item["action"] = "cover"
		if upgradeAxis && sim >= 0.90 {
			item["reason"] = "正文基本一致，本地歌词没有时间轴；可用平台版本补时间轴"
		} else {
			item["reason"] = "差异较大，勾选后才覆盖"
		}
	}
	return item
}
