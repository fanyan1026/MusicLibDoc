package main

// 专辑下载预览：只读生成「本地歌词 vs 平台候选」的差异，不写盘。
// 前端用它做整张一次确认：缺歌词的直接列出，已有歌词的默认保留，勾选后才覆盖。

import (
	"errors"
	"strings"
	"sync"
)

func previewAlbumDownload(albumID string, forceAll bool) (Obj, error) {
	return previewAlbumDownloadWithCfg(loadConfig(), albumID, forceAll)
}

// previewAlbumDownloadWithCfg 与 previewAlbumDownload 相同，但允许传入带任务
// context 的 cfg：任务化后，逐首检索平台歌词的网络请求必须绑定任务的 ctx，
// 取消任务时才能中断在途请求，而不是后台继续跑完。
func previewAlbumDownloadWithCfg(cfg Obj, albumID string, forceAll bool) (Obj, error) {
	if strings.TrimSpace(albumID) == "" {
		return nil, errors.New("缺少 album_id")
	}
	tracks := albumTracks(albumID)
	if len(tracks) == 0 {
		return nil, errors.New("专辑里没有曲目")
	}
	allMeta := loadAlbumMeta()
	meta := albumMetaFor(allMeta, albumID)
	songs := asList(meta["songs"])
	state := str(meta["state"])
	matched := len(songs) > 0 && state != "none" && state != "review"

	first := tracks[0]
	albumName := str(meta["name"])
	if albumName == "" {
		albumName = str(first["album_name"])
	}
	if albumName == "" {
		albumName = str(first["album"])
	}
	artist := str(first["album_artist"])
	if artist == "" {
		artist = str(first["artist"])
	}
	base := Obj{
		"ok": true, "album_id": albumID, "album_name": albumName, "artist": artist,
		"matched": matched, "state": state, "tracks": len(tracks),
	}
	if !matched {
		base["message"] = "这张专辑还没有匹配平台专辑"
		return base, nil
	}
	base["platform"] = Obj{
		"source": str(meta["source"]), "id": str(meta["id"]), "name": str(meta["name"]),
		"songs_total": len(songs), "manual": meta["manual"] == true,
	}

	items := make([]Obj, len(tracks))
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

	counts := Obj{"total": len(items), "missing": 0, "download": 0, "cover": 0,
		"skip": 0, "similar_skip": 0, "locked": 0, "no_candidate": 0}
	for _, it := range items {
		switch str(it["status"]) {
		case "missing":
			counts["missing"] = numOr(counts["missing"], 0) + 1
		case "instrumental":
		}
		switch str(it["action"]) {
		case "download":
			counts["download"] = numOr(counts["download"], 0) + 1
		case "cover":
			counts["cover"] = numOr(counts["cover"], 0) + 1
		case "skip":
			counts["skip"] = numOr(counts["skip"], 0) + 1
			if it["diff"] != nil {
				counts["similar_skip"] = numOr(counts["similar_skip"], 0) + 1
			}
		case "locked":
			counts["locked"] = numOr(counts["locked"], 0) + 1
		case "no_candidate", "no_slot":
			counts["no_candidate"] = numOr(counts["no_candidate"], 0) + 1
		}
	}
	base["items"] = items
	base["counts"] = counts
	return base, nil
}

func previewLocalLyric(track Obj) string {
	// 预览必须读完整 .lrc：readVerifyBody 会剥掉时间轴和元数据，只适合正文核对。
	p := str(track["lrc_path"])
	if p == "" {
		return ""
	}
	raw, err := readRaw(p)
	if err != nil {
		return ""
	}
	return detectEncoding(raw).Text
}

func previewOneTrack(track Obj, cfg Obj, allMeta, albumMeta Obj, forceAll bool) Obj {
	id := str(track["id"])
	name := str(track["name"])
	if name == "" {
		name = str(track["title"])
	}
	item := Obj{"id": id, "name": name, "path": str(track["path"]),
		"lrc_path": str(track["lrc_path"]), "status": "missing", "action": "no_slot",
		"reason": "平台曲目表没有对应槽位"}
	if b, _ := track["instrumental"].(bool); b {
		item["status"] = "instrumental"
		item["action"] = "instrumental"
		item["reason"] = "纯音乐，跳过"
		return item
	}
	hasLrc := str(track["lrc_path"]) != ""
	local := ""
	if hasLrc {
		item["status"] = "existing"
		local = previewLocalLyric(track)
	}
	locked := lyricLocked(track)
	if hasLrc && locked {
		item["status"] = "locked"
		item["action"] = "locked"
		item["reason"] = "人工已确认或手动标记，默认锁定"
	}

	localQ := Quality{}
	localLines := 0
	if hasLrc {
		localQ = analyzeLyric(local, track, 0)
		localLines = lyricLineCount(local)
	}
	item["local"] = Obj{"text": local, "lines": localLines,
		"coverage": roundN(localQ.Coverage, 2), "sync": localQ.Sync}

	item["status"] = "missing"
	if hasLrc {
		item["status"] = "existing"
	}
	slot := slotForTrack(track, allMeta)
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
	pr := pickLyric(track, cfg, slot, allMeta, nil, 3, 4, albumPerfect(track, allMeta))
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

	cand := Obj{"source": pr.Cand.Source, "id": pr.Cand.ID, "title": pr.Cand.Title,
		"score": round1(pr.Score), "quality": round1(pr.Quality.Score),
		"how": pr.How, "lines": pr.Quality.Lines,
		"coverage": roundN(pr.Quality.Coverage, 2), "text": pr.Text}
	item["candidate"] = cand

	if !hasLrc {
		item["status"] = "missing"
		item["action"] = "download"
		item["reason"] = "本地无歌词，将下载"
		return item
	}

	sim := lyricSimilarity(local, pr.Text)
	candLines := len(matchScript(lyricCompareLines(local), lyricCompareLines(pr.Text)))
	lineDelta := candLines - localLines
	identical := sim >= 0.995 && lineDelta == 0
	// 本地是纯文本时没有时间轴，平台有轴；即使正文一致，也值得换成平台版补轴。
	noTimeline := localQ.Coverage <= 0.01
	upgradeAxis := noTimeline && pr.Quality.Coverage >= 0.30
	// 「差异不大」：正文相似、行数接近，且平台候选的时间轴覆盖不比本地差。
	// 满足就默认跳过；差异大才列出来让人确认覆盖。
	closeEnough := sim >= 0.90 && lineDelta >= -2 && lineDelta <= 2 &&
		pr.Quality.Coverage+0.03 >= localQ.Coverage && !upgradeAxis
	item["diff"] = Obj{"sim": roundN(sim, 3), "line_delta": lineDelta,
		"coverage_before": roundN(localQ.Coverage, 2),
		"coverage_after":  roundN(pr.Quality.Coverage, 2), "identical": identical,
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
