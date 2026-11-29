package main

// 选一份「最贴这首音频」的平台歌词（等值移植 1.8.38 的 core/choose.py）。
//
// 1) 平台曲目表已定位到单曲 id（整张对齐拿到 song_id）→ 按 id 直取，覆盖合格就用；
// 2) 否则多源检索 → 抓前 N 个候选正文 → 先按「时间轴能否铺满音频」分档，再按分数挑；
// 3) 覆盖都偏低时，用平台曲目表的原条目兜底（加长版尾声常有大段纯音乐，覆盖低不代表错）。
// 4) trusted=True（专辑版本与本地曲目一一对上）时不再用匹配度/覆盖率卡候选。

import (
	"fmt"
	"sort"
)

// PickResult 对应 Python pick() 的返回 dict。
type PickResult struct {
	Cand    Candidate
	Text    string
	Quality Quality
	Score   float64
	How     string // album_perfect / direct / direct_lowcov / search / album_perfect_lowcov / slot_fallback
}

func noopLog(string, string) {}

// albumTracks 取某张专辑下的本地曲目（对应 Python cfg.load_db()["tracks"] 过滤 album_id）。
func albumTracks(albumID string) []Obj {
	var out []Obj
	for _, t := range trackList() {
		if str(t["album_id"]) == albumID {
			out = append(out, t)
		}
	}
	return out
}

func albumMetaFor(albumMeta Obj, albumID string) Obj {
	if albumMeta == nil || albumID == "" {
		return Obj{}
	}
	m, _ := albumMeta[albumID].(Obj)
	return m
}

func metaTrusted(m Obj) bool {
	if len(asList(m["songs"])) == 0 {
		return false
	}
	if b, _ := m["manual"].(bool); b {
		return true
	}
	s := str(m["state"])
	return s == "auto" || s == "auto_version"
}

// slotForTrack 给单曲拿到它在平台曲目表里的槽位（{no,title,song_id,duration}），没有就 nil。
func slotForTrack(track Obj, albumMeta Obj) Obj {
	aid := str(track["album_id"])
	if aid == "" {
		return nil
	}
	m := copyObj(albumMetaFor(albumMeta, aid))
	if !metaTrusted(m) {
		return nil
	}
	if len(asList(m["songs_meta"])) == 0 && str(m["id"]) != "" && str(m["source"]) != "" {
		if det := albumDetailFor(loadConfig(), str(m["source"]), str(m["id"])); det != nil &&
			len(det.SongsMeta) > 0 {
			m["songs_meta"] = songsMetaToObj(det.SongsMeta)
		}
	}
	if len(asList(m["songs_meta"])) == 0 {
		return nil
	}
	tracks := albumTracks(aid)
	smap, _ := trackSlotMap(tracks, m)
	return smap[str(track["id"])]
}

// albumPerfect 专辑版本与本地曲目一一对上（数量相同、每首都定位到平台单曲）。
func albumPerfect(track Obj, albumMeta Obj) bool {
	aid := str(track["album_id"])
	if aid == "" {
		return false
	}
	m := albumMetaFor(albumMeta, aid)
	if len(asList(m["songs"])) == 0 || len(asList(m["songs_meta"])) == 0 || !metaTrusted(m) {
		return false
	}
	tracks := albumTracks(aid)
	if len(tracks) == 0 || len(tracks) != len(asList(m["songs"])) {
		return false
	}
	smap, _ := trackSlotMap(tracks, m)
	return len(smap) == len(tracks)
}

func songsMetaToObj(list []SongMeta) []interface{} {
	out := make([]interface{}, 0, len(list))
	for _, s := range list {
		out = append(out, Obj{"id": s.ID, "name": s.Name, "duration": s.Duration})
	}
	return out
}

func asList(v interface{}) []interface{} {
	if l, ok := v.([]interface{}); ok {
		return l
	}
	return nil
}

func pickLog(logf func(string, string)) func(string, string) {
	if logf == nil {
		return noopLog
	}
	return logf
}

// pickLyric 等价 choose.pick。
func pickLyric(track Obj, cfg Obj, slot Obj, albumMeta Obj,
	logf func(string, string), limitPer, topN int, trusted bool) *PickResult {
	emit := pickLog(logf)
	if limitPer <= 0 {
		limitPer = 3
	}
	if topN <= 0 {
		topN = 4
	}
	minScore := 0
	if !trusted {
		minScore = cfgInt(cfg, "min_match_score")
		if minScore <= 0 {
			minScore = 65
		}
	}
	// 1) 平台曲目表精确到单曲 id：有 id 就以这份歌词为准，不再按歌名换源
	if slot != nil && str(slot["song_id"]) != "" {
		m := albumMetaFor(albumMeta, str(track["album_id"]))
		src := str(m["source"])
		if src == "" {
			src = "网易云"
		}
		direct := Candidate{Source: src, ID: str(slot["song_id"]), Title: str(slot["title"]),
			Duration: numOr(slot["duration"], 0)}
		dtext := ensureLyric(cfg, &direct)
		if dtext == "" {
			emit("warn", fmt.Sprintf("平台曲目表指向的单曲没有取到歌词，按规则不按歌名换源：%s → 第 %s 首《%s》",
				str(track["name"]), str(slot["no"]), str(slot["title"])))
			return nil
		}
		// 直取到的是平台曲目，但要判断它能不能覆盖本地这首音频：
		// 本地是剪辑版/加长版时，平台时长会把覆盖率算错，导致合格歌词被
		// 误判成“覆盖不足”并降级到按歌名搜索。优先用本地音频时长。
		q := analyzeDirectLyric(dtext, track, direct.Duration)
		// trusted 只是专辑版本可信，不代表候选歌词有时间轴；没时间轴的文本
		// 不能按 95 分直接选中，否则保存时必然失败/只能退化成纯音乐。
		if trusted && q.Sync && timelineOK(q) {
			direct.Text = dtext
			emit("info", fmt.Sprintf("专辑已完美对上版本，按平台第 %s 首直取（%d 行，覆盖 %.0f%%，不再看匹配度）",
				str(slot["no"]), q.Lines, q.Coverage*100))
			return &PickResult{Cand: direct, Text: dtext, Quality: q, Score: 95, How: "album_perfect"}
		}
		if q.Sync && timelineOK(q) {
			direct.Text = dtext
			emit("info", fmt.Sprintf("按平台曲目表直取：%s → 第 %s 首《%s》（%d 行，覆盖 %.0f%%）",
				str(track["name"]), str(slot["no"]), str(slot["title"]), q.Lines, q.Coverage*100))
			return &PickResult{Cand: direct, Text: dtext, Quality: q, Score: 95, How: "direct"}
		}
		if q.Sync {
			// 有平台 id 就信这份歌词。覆盖偏低也不搜歌名换源，只标记待确认。
			direct.Text = dtext
			emit("warn", fmt.Sprintf("平台槽位歌词覆盖偏低，保留直取并标记待确认：%s（%d 行，覆盖 %.0f%%，空白 %.0fs）",
				str(track["name"]), q.Lines, q.Coverage*100, q.TailGap))
			return &PickResult{Cand: direct, Text: dtext, Quality: q, Score: 90, How: "direct_lowcov"}
		}
		emit("warn", fmt.Sprintf("平台槽位歌词没有可用时间轴，按规则不按歌名换源：%s → 第 %s 首《%s》",
			str(track["name"]), str(slot["no"]), str(slot["title"])))
		return nil
	}

	// 2) 多源检索
	cands := searchAll(track, cfg, limitPer)
	syncCands := make([]Candidate, 0, len(cands))
	for _, c := range cands {
		if c.HasSync {
			syncCands = append(syncCands, c)
		}
	}
	var enriched []Enriched
	var lowcov []Enriched
	if len(syncCands) > 0 {
		enriched = enrichCandidates(track, syncCands, cfg, topN)
		ranked := make([]Enriched, len(enriched))
		copy(ranked, enriched)
		sort.SliceStable(ranked, func(i, j int) bool {
			oi, oj := 0, 0
			if timelineOK(ranked[i].Quality) {
				oi = 1
			}
			if timelineOK(ranked[j].Quality) {
				oj = 1
			}
			if oi != oj {
				return oi > oj
			}
			return ranked[i].FinalScore > ranked[j].FinalScore
		})
		for i := range ranked {
			c := ranked[i].Cand
			q := ranked[i].Quality
			if !q.Sync || ranked[i].FinalScore < float64(minScore) {
				continue
			}
			if !timelineOK(q) {
				lowcov = append(lowcov, ranked[i])
				continue
			}
			c.Text = ranked[i].Text
			return &PickResult{Cand: c, Text: ranked[i].Text, Quality: q,
				Score: ranked[i].FinalScore, How: "search"}
		}
		if len(lowcov) > 0 {
			if trusted {
				best := lowcov[0]
				best.Cand.Text = best.Text
				emit("info", "专辑已完美对上版本，采用覆盖偏低但最贴合的候选："+str(track["name"]))
				return &PickResult{Cand: best.Cand, Text: best.Text, Quality: best.Quality,
					Score: best.FinalScore, How: "album_perfect_lowcov"}
			}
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
			emit("warn", fmt.Sprintf("候选时间轴覆盖都偏低：%s（%s）", str(track["name"]), parts))
		}
	}

	// 3) 无平台 id 时才按歌名检索择优；有 id 的情况已在上面直接返回
	top := 0.0
	if len(enriched) > 0 {
		top = enriched[0].FinalScore
	}
	emit("warn", fmt.Sprintf("未找到可信匹配：%s（最高 %.0f 分且时间轴覆盖不足）", str(track["name"]), top))
	return nil
}

// analyzeDirectLyric 用本地音频时长评估槽位直取的歌词覆盖度。
// 平台曲目时长只适合评估平台那一版；本地是剪辑版/加长版时，用它会误判 timelineOK。
// 本地时长缺失（0）时才退回平台时长。
func analyzeDirectLyric(text string, track Obj, platformDuration float64) Quality {
	duration := numOr(track["duration"], 0)
	if duration <= 0 {
		duration = platformDuration
	}
	return analyzeLyric(text, track, duration)
}

// chooseForTrack 组装槽位 + trusted 后调用 pickLyric（下载/重下都走这里）。
func chooseForTrack(rec Obj, cfg Obj, logf func(string, string)) *PickResult {
	albumMeta := loadAlbumMeta()
	slot := slotForTrack(rec, albumMeta)
	trusted := slot != nil && albumPerfect(rec, albumMeta)
	return pickLyric(rec, cfg, slot, albumMeta, logf, 3, 4, trusted)
}
