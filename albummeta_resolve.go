package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// overlapTitles 等价 albummeta._overlap → (命中数, 本地命中率, 平台覆盖率)
func overlapTitles(localTitles, remoteTitles []string) (int, float64, float64) {
	var loc, rem []string
	for _, t := range localTitles {
		if k := albumMetaKey(t); k != "" {
			loc = append(loc, k)
		}
	}
	for _, t := range remoteTitles {
		if k := albumMetaKey(t); k != "" {
			rem = append(rem, k)
		}
	}
	if len(loc) == 0 || len(rem) == 0 {
		return 0, 0.0, 0.0
	}
	remSet := map[string]bool{}
	for _, r := range rem {
		remSet[r] = true
	}
	hit := 0
	for _, a := range loc {
		if remSet[a] {
			hit++
			continue
		}
		matched := false
		for _, b := range rem {
			if runeLen(a) >= 3 && runeLen(b) >= 3 && (strings.Contains(a, b) || strings.Contains(b, a)) {
				matched = true
				break
			}
		}
		if matched {
			hit++
		}
	}
	return hit, float64(hit) / float64(len(loc)), float64(hit) / float64(len(rem))
}

func uniqAlbumsByName(cands []AlbumItem) []AlbumItem {
	var out []AlbumItem
	seen := map[string]bool{}
	for _, c := range cands {
		if c.ID == "" {
			continue
		}
		k := fmt.Sprintf("%s\x00%s\x00%d", c.Source, albumMetaKey(c.Name), c.Year)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, c)
	}
	return out
}

func orDefaultInt(v, def int) int {
	if v == 0 {
		return def
	}
	return v
}

func sizeScore(trackCount, size int) float64 {
	if trackCount == 0 || size == 0 {
		return 0
	}
	diff := trackCount - size
	if diff < 0 {
		diff = -diff
	}
	switch {
	case diff == 0:
		return 1.0
	case diff <= 2:
		return 0.6
	case diff <= 5:
		return 0.2
	}
	return 0
}

// ---------- 版本列表 ----------

func albumVersionsPy(cfg Obj, artist, albumHint string, localTitles []string, trackCount, limit, detailTop int, platforms []string) []Obj {
	hint := cleanAlbumName(albumHint)
	if trackCount == 0 {
		trackCount = len(localTitles)
	}
	if limit <= 0 {
		limit = 8
	}
	if detailTop <= 0 {
		detailTop = 16
	}
	allow := func(src string) bool {
		if len(platforms) == 0 {
			return true
		}
		for _, p := range platforms {
			if p == src {
				return true
			}
		}
		return false
	}
	var cands []AlbumItem
	if allow("网易云") {
		cands = append(cands, albumSearch(cfg, artist, hint, limit)...)
	}
	if allow("QQ音乐") {
		cands = append(cands, qqArtistAlbums(cfg, artist, 0)...)
	}
	if len(cands) == 0 {
		cands = append(cands, qqAlbumSearch(cfg, strings.TrimSpace(hint+" "+artist), limit)...)
	}
	if len(cands) == 0 {
		return nil
	}
	cands = uniqAlbumsByName(cands)
	if len(platforms) > 0 {
		var keep []AlbumItem
		for _, c := range cands {
			if allow(c.Source) {
				keep = append(keep, c)
			}
		}
		cands = keep
		if len(cands) == 0 {
			return nil
		}
	}
	type scored struct {
		AlbumItem
		nameScore   float64
		artistScore float64
	}
	var list []scored
	seen := map[string]bool{}
	for _, c := range cands {
		if c.ID == "" {
			continue
		}
		k := c.Source + "\x00" + c.ID
		if seen[k] {
			continue
		}
		seen[k] = true
		nameS := pSim(hint, c.Name)
		if v := pSim(albumMetaKey(hint), albumMetaKey(c.Name)); v > nameS {
			nameS = v
		}
		artS := 0.5
		if artist != "" {
			artS = pSim(artist, c.Artist)
		}
		if nameS < 0.6 && !(nameS >= 0.5 && artS >= 0.9) {
			continue
		}
		list = append(list, scored{AlbumItem: c, nameScore: roundN(nameS, 3), artistScore: roundN(artS, 3)})
	}
	sort.SliceStable(list, func(i, j int) bool {
		si := list[i].nameScore*0.7 + list[i].artistScore*0.3
		sj := list[j].nameScore*0.7 + list[j].artistScore*0.3
		return si > sj
	})
	var top []scored
	nameCnt := map[string]int{}
	for _, c := range list {
		k := albumMetaKey(c.Name)
		if nameCnt[k] >= 3 {
			continue
		}
		nameCnt[k]++
		top = append(top, c)
		if len(top) >= detailTop {
			break
		}
	}
	details := map[string]*AlbumDetail{}
	if len(top) > 0 {
		var mu sync.Mutex
		var wg sync.WaitGroup
		sem := make(chan struct{}, 3)
		for _, c := range top {
			wg.Add(1)
			go func(c scored) {
				defer wg.Done()
				sem <- struct{}{}
				det := detailCached(cfg, c.Source, c.ID)
				<-sem
				mu.Lock()
				details[c.Source+"\x00"+c.ID] = det
				mu.Unlock()
			}(c)
		}
		wg.Wait()
	}
	var out []Obj
	for _, c := range top {
		det := details[c.Source+"\x00"+c.ID]
		var songs []string
		var songsMeta []SongMeta
		name, artistName, year, detSize := "", "", 0, 0
		if det != nil {
			songs = det.Songs
			songsMeta = det.SongsMeta
			name, artistName, year, detSize = det.Name, det.Artist, det.Year, det.Size
		}
		hit, locRate, remRate := 0, 0.0, 0.0
		if len(songs) > 0 {
			hit, locRate, remRate = overlapTitles(localTitles, songs)
		}
		size := detSize
		if size == 0 {
			size = c.Size
		}
		sScore := sizeScore(trackCount, size)
		score := c.nameScore*0.35 + c.artistScore*0.15 + sScore*0.15 + locRate*0.35
		var missing, extra []string
		if len(songs) > 0 && len(localTitles) > 0 {
			loc := map[string]bool{}
			for _, t := range localTitles {
				if k := albumMetaKey(t); k != "" {
					loc[k] = true
				}
			}
			remMap := map[string]string{}
			for _, s := range songs {
				if k := albumMetaKey(s); k != "" {
					remMap[k] = s
				}
			}
			for k, s := range remMap {
				has := loc[k]
				if !has {
					for x := range loc {
						if runeLen(k) >= 3 && runeLen(x) >= 3 && (strings.Contains(k, x) || strings.Contains(x, k)) {
							has = true
							break
						}
					}
				}
				if !has {
					missing = append(missing, s)
				}
			}
			for _, t := range localTitles {
				kt := albumMetaKey(t)
				has := false
				for k := range remMap {
					if kt == k {
						has = true
						break
					}
					if runeLen(kt) >= 3 && runeLen(k) >= 3 && (strings.Contains(kt, k) || strings.Contains(k, kt)) {
						has = true
						break
					}
				}
				if !has {
					extra = append(extra, t)
				}
			}
		}
		if name == "" {
			name = c.Name
		}
		if artistName == "" {
			artistName = c.Artist
		}
		if artistName == "" {
			artistName = artist
		}
		if year == 0 {
			year = c.Year
		}
		out = append(out, Obj{
			"source": c.Source, "id": c.ID, "name": name, "artist": artistName, "year": year,
			"tracks_total": size, "name_score": c.nameScore, "artist_score": c.artistScore,
			"size_score": roundN(sScore, 2), "title_hits": hit, "title_rate": roundN(locRate, 3),
			"coverage": roundN(remRate, 3), "score": roundN(score, 3),
			"songs_sample": toAnySlice(limitStrings(songs, 12)), "songs": toAnySlice(songs),
			"songs_meta":        songsMetaAny(songsMeta),
			"songs_only_remote": toAnySlice(limitStrings(missing, 12)),
			"songs_only_local":  toAnySlice(limitStrings(extra, 12)),
			"has_detail":        len(songs) > 0,
			"sources":           []interface{}{c.Source},
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return numOr(out[i]["score"], 0) > numOr(out[j]["score"], 0) })
	bestRate := 0.0
	for _, v := range out {
		if r := numOr(v["title_rate"], 0); r > bestRate {
			bestRate = r
		}
	}
	if len(out) == 0 || bestRate < 0.5 {
		fb := trackMatchCandidates(cfg, artist, localTitles, trackCount, 12, 8)
		have := map[string]bool{}
		for _, v := range out {
			have[str(v["source"])+"\x00"+str(v["id"])] = true
		}
		for _, v := range fb {
			if have[str(v["source"])+"\x00"+str(v["id"])] {
				continue
			}
			ns := pSim(hint, str(v["name"]))
			if x := pSim(albumMetaKey(hint), albumMetaKey(str(v["name"]))); x > ns {
				ns = x
			}
			v["name_score"] = roundN(ns, 3)
			out = append(out, v)
		}
		sort.SliceStable(out, func(i, j int) bool {
			return numOr(out[i]["score"], 0) > numOr(out[j]["score"], 0)
		})
	}
	if trackCount > 0 && len(out) > 0 {
		lo := int(0.15 * float64(trackCount))
		if lo < 1 {
			lo = 1
		}
		hi := 3*trackCount + 2
		keep := []Obj{out[0]}
		for _, v := range out[1:] {
			n := int(numOr(v["tracks_total"], 0))
			rate := numOr(v["title_rate"], 0)
			nameS := numOr(v["name_score"], 0)
			hasDetail, _ := v["has_detail"].(bool)
			if n > 0 && n >= lo && n <= hi && (rate > 0 || nameS >= 0.6) {
				keep = append(keep, v)
			} else if (n == 0 || !hasDetail) && nameS >= 0.7 && numOr(v["artist_score"], 0) >= 0.9 {
				keep = append(keep, v)
			}
		}
		out = keep
	}
	return mergeSameVersion(out)
}

func limitStrings(list []string, n int) []string {
	if len(list) > n {
		return list[:n]
	}
	return list
}

func songsMetaAny(list []SongMeta) []interface{} {
	out := make([]interface{}, 0, len(list))
	for _, s := range list {
		out = append(out, Obj{"id": s.ID, "name": s.Name, "duration": s.Duration})
	}
	return out
}

// mergeSameVersion 等价 albummeta._merge_same_version：同名 + 同曲目数视为同一个版本。
func mergeSameVersion(items []Obj) []Obj {
	var merged []Obj
	for _, it := range items {
		found := false
		for i := range merged {
			m := merged[i]
			if albumMetaKey(str(m["name"])) == albumMetaKey(str(it["name"])) &&
				int(numOr(m["tracks_total"], 0)) == int(numOr(it["tracks_total"], 0)) &&
				int(numOr(it["tracks_total"], 0)) != 0 {
				srcs, _ := m["sources"].([]interface{})
				srcs = append(srcs, it["source"])
				if numOr(it["score"], 0) > numOr(m["score"], 0) {
					for k, v := range it {
						m[k] = v
					}
				}
				m["sources"] = srcs
				h1 := int(numOr(m["title_hits"], 0))
				h2 := int(numOr(it["title_hits"], 0))
				if h2 > h1 {
					h1 = h2
				}
				m["title_hits"] = h1
				found = true
				break
			}
		}
		if !found {
			cp := Obj{}
			for k, v := range it {
				cp[k] = v
			}
			cp["sources"] = []interface{}{it["source"]}
			merged = append(merged, cp)
		}
	}
	return merged
}

// trackMatchCandidates 等价 albummeta.track_match_candidates：按「歌手全部专辑 × 曲目表重合度」找。
func trackMatchCandidates(cfg Obj, artist string, localTitles []string, trackCount, limit, maxDetail int) []Obj {
	var titles []string
	for _, t := range localTitles {
		if strings.TrimSpace(t) != "" {
			titles = append(titles, t)
		}
	}
	if len(titles) == 0 || artist == "" {
		return nil
	}
	if trackCount == 0 {
		trackCount = len(titles)
	}
	if limit <= 0 {
		limit = 12
	}
	if maxDetail <= 0 {
		maxDetail = 8
	}
	cands := albumSearchArtist(cfg, artist, limit)
	cands = append(cands, qqArtistAlbums(cfg, artist, 0)...)
	cands = append(cands, qqAlbumSearch(cfg, artist, 8)...)
	var out []Obj
	seen := map[string]bool{}
	for _, c := range cands {
		if c.ID == "" {
			continue
		}
		k := c.Source + "\x00" + c.ID
		if seen[k] {
			continue
		}
		seen[k] = true
		size := c.Size
		if size > 0 && trackCount > 0 {
			if !(0.5*float64(trackCount) <= float64(size) && float64(size) <= 2.2*float64(trackCount)) {
				continue
			}
		}
		if len(out) >= maxDetail {
			break
		}
		det := detailCached(cfg, c.Source, c.ID)
		if det == nil || len(det.Songs) == 0 {
			continue
		}
		hit, locRate, remRate := overlapTitles(titles, det.Songs)
		if hit < 2 || locRate < 0.55 {
			continue
		}
		size = det.Size
		if size == 0 {
			size = len(det.Songs)
		}
		sScore := sizeScore(trackCount, size)
		artS := pSim(artist, det.Artist)
		if artS == 0 {
			artS = pSim(artist, c.Artist)
		}
		name := det.Name
		if name == "" {
			name = c.Name
		}
		web := det.Artist
		if web == "" {
			web = c.Artist
		}
		if web == "" {
			web = artist
		}
		year := det.Year
		if year == 0 {
			year = c.Year
		}
		out = append(out, Obj{
			"source": c.Source, "id": c.ID, "name": name, "artist": web, "year": year,
			"tracks_total": size, "name_score": 0.0, "artist_score": roundN(artS, 3),
			"size_score": roundN(sScore, 2), "title_hits": hit, "title_rate": roundN(locRate, 3),
			"coverage":     roundN(remRate, 3),
			"score":        roundN(locRate*0.70+artS*0.20+sScore*0.10, 3),
			"songs_sample": toAnySlice(limitStrings(det.Songs, 12)), "songs": toAnySlice(det.Songs),
			"songs_meta":        songsMetaAny(det.SongsMeta),
			"songs_only_remote": []interface{}{}, "songs_only_local": []interface{}{},
			"has_detail": true, "match_by": "tracks", "sources": []interface{}{c.Source},
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return numOr(out[i]["score"], 0) > numOr(out[j]["score"], 0) })
	return out
}

// resolvePy 等价 albummeta.resolve：给出 auto / auto_version / review / none 三档。
func resolvePy(cfg Obj, artist, albumHint string, trackCount int, localTitles []string) Obj {
	hint := cleanAlbumName(albumHint)
	versions := albumVersionsPy(cfg, artist, hint, localTitles, trackCount, 8, 16, nil)
	if len(versions) == 0 {
		return nil
	}
	best := versions[0]
	byTracks := str(best["match_by"]) == "tracks"
	if !byTracks && numOr(best["name_score"], 0) < 0.72 {
		return nil
	}
	if artist != "" && numOr(best["artist_score"], 0) < 0.35 {
		return nil
	}
	// 注：Python 里 second 只参与「review 内部置信度」判断，两个分支的结论都是 review，
	// 所以这里不再单独保留该变量（结果与老版一致）。
	diff := int(numOr(best["tracks_total"], 0)) - trackCount
	if diff < 0 {
		diff = -diff
	}
	hasDetail, _ := best["has_detail"].(bool)
	state := "review"
	if byTracks {
		if numOr(best["title_rate"], 0) >= 0.85 && diff <= 2 {
			state = "auto"
		} else {
			state = "auto_version"
		}
	} else if !hasDetail {
		if numOr(best["name_score"], 0) >= 0.95 &&
			(artist == "" || numOr(best["artist_score"], 0) >= 0.7) {
			state = "auto"
		}
	} else if numOr(best["name_score"], 0) >= 0.85 &&
		(artist == "" || numOr(best["artist_score"], 0) >= 0.6) &&
		numOr(best["title_rate"], 0) >= 0.7 && diff <= 2 {
		state = "auto"
	} else if numOr(best["title_rate"], 0) >= 0.7 {
		state = "auto_version"
	}
	var alts []interface{}
	for i, v := range versions {
		if i >= 4 {
			break
		}
		alts = append(alts, Obj{"name": str(v["name"]), "source": str(v["source"]),
			"year": numOr(v["year"], 0), "tracks_total": numOr(v["tracks_total"], 0),
			"id": str(v["id"]), "score": numOr(v["score"], 0),
			"title_hits": numOr(v["title_hits"], 0), "title_rate": numOr(v["title_rate"], 0)})
	}
	webArtist := str(best["artist"])
	if webArtist == "" {
		webArtist = artist
	}
	return Obj{
		"name": str(best["name"]), "artist": webArtist, "year": numOr(best["year"], 0),
		"source": str(best["source"]), "id": str(best["id"]),
		"tracks_total": numOr(best["tracks_total"], 0),
		"songs":        best["songs"], "songs_meta": best["songs_meta"],
		"score": numOr(best["score"], 0), "name_score": numOr(best["name_score"], 0),
		"title_hits": numOr(best["title_hits"], 0), "title_rate": numOr(best["title_rate"], 0),
		"version_count": len(versions), "match_by": orDefault(str(best["match_by"]), "name"),
		"state": state, "auto": state == "auto" || state == "auto_version",
		"ambiguous": state != "auto", "version_diff": diff,
		"alternatives": alts, "hint": hint, "track_count": trackCount,
		"ts": time.Now().Unix(),
	}
}

// ---------- 槽位映射 / 版本贴合 ----------

// songKeyOf 用 verify._song_key 口径（先去掉括注再归一），与老版判重一致。

// similarTitle 等价 albummeta._similar_title。
func similarTitle(a, b string) bool {
	ka, kb := verifySongKey(a), verifySongKey(b)
	if ka == "" || kb == "" {
		return false
	}
	if ka == kb {
		return true
	}
	baseA, baseB := verifySongKey(splitBracketHead(a)), verifySongKey(splitBracketHead(b))
	if baseA != "" && baseA == baseB && runeLen(ka) >= 4 && runeLen(kb) >= 4 {
		return true
	}
	if runeLen(ka) >= 4 && runeLen(kb) >= 4 {
		return pSim(ka, kb) >= 0.86 || (baseA != "" && baseA == baseB)
	}
	return false
}

func splitBracketHead(s string) string {
	for i, r := range s {
		switch r {
		case '[', '(', '（', '【':
			return s[:i]
		}
	}
	return s
}

// trackSlotMap 等价 albummeta.track_slot_map：本地曲目对到平台曲目表槽位。
func trackSlotMap(tracks []Obj, meta Obj) (map[string]Obj, string) {
	var songs []string
	if list, ok := meta["songs"].([]interface{}); ok {
		for _, x := range list {
			songs = append(songs, str(x))
		}
	} else if list, ok := meta["songs"].([]string); ok {
		songs = list
	}
	if len(songs) == 0 {
		return map[string]Obj{}, "no_songs"
	}
	var smeta []SongMeta
	if list, ok := meta["songs_meta"].([]interface{}); ok {
		for _, x := range list {
			m, ok := x.(Obj)
			if !ok {
				if mm, ok2 := x.(map[string]interface{}); ok2 {
					m = Obj(mm)
				}
			}
			if m == nil {
				continue
			}
			smeta = append(smeta, SongMeta{ID: str(m["id"]), Name: str(m["name"]),
				Duration: numOr(m["duration"], 0)})
		}
	}
	slots := map[string][]int{}
	for i, s := range songs {
		if k := verifySongKey(s); k != "" {
			slots[k] = append(slots[k], i+1)
		}
	}
	out := map[string]Obj{}
	used := map[int]bool{}
	strong, weak := 0, 0
	info := func(i int, how string) Obj {
		d := Obj{"no": i, "title": songs[i-1], "song_id": "", "duration": 0.0, "how": how}
		if i-1 < len(smeta) {
			d["song_id"] = smeta[i-1].ID
			d["duration"] = smeta[i-1].Duration
		}
		return d
	}
	// 本地按音轨号排序
	seq := make([]Obj, len(tracks))
	copy(seq, tracks)
	noOf := func(t Obj) int {
		s := strings.TrimLeft(str(t["track_no"]), "0")
		if s == "" {
			return 0
		}
		n, err := strconv.Atoi(s)
		if err != nil {
			return 0
		}
		return n
	}
	sort.SliceStable(seq, func(i, j int) bool {
		ni, nj := noOf(seq[i]), noOf(seq[j])
		if ni != nj {
			return ni < nj
		}
		return str(seq[i]["title"]) < str(seq[j]["title"])
	})
	var aElems, bElems []string
	for i, t := range seq {
		k := verifySongKey(str(t["title"]))
		if k == "" {
			k = strconv.Itoa(i)
		}
		aElems = append(aElems, k)
	}
	for i, s := range songs {
		k := verifySongKey(s)
		if k == "" {
			k = strconv.Itoa(i)
		}
		bElems = append(bElems, k)
	}
	for _, blk := range pyBlocks(aElems, bElems) {
		for k := 0; k < blk[2]; k++ {
			t := seq[blk[0]+k]
			i := blk[1] + k + 1
			out[str(t["id"])] = info(i, "strong")
			used[i] = true
			strong++
		}
	}
	for _, t := range seq {
		if _, ok := out[str(t["id"])]; ok {
			continue
		}
		for i, s := range songs {
			n := i + 1
			if used[n] {
				continue
			}
			if similarTitle(str(t["title"]), s) {
				out[str(t["id"])] = info(n, "weak")
				used[n] = true
				weak++
				break
			}
		}
	}
	for _, t := range seq {
		if _, ok := out[str(t["id"])]; ok {
			continue
		}
		var cand []int
		for _, i := range slots[verifySongKey(str(t["title"]))] {
			if !used[i] {
				cand = append(cand, i)
			}
		}
		if len(cand) == 1 {
			n := cand[0]
			out[str(t["id"])] = info(n, "weak")
			used[n] = true
			weak++
		}
	}
	if len(smeta) > 0 {
		refineSlotsByDuration(seq, smeta, songs, out)
	}
	kind := "goods"
	if len(out) == len(tracks) && weak == 0 {
		kind = "strong"
	} else if len(out) > 0 {
		kind = "weak"
	}
	return out, kind
}

func refineSlotsByDuration(loc []Obj, smeta []SongMeta, songs []string, out map[string]Obj) int {
	changed := 0
	owner := map[int]string{}
	for _, t := range loc {
		if s, ok := out[str(t["id"])]; ok {
			owner[int(numOr(s["no"], 0))] = str(t["id"])
		}
	}
	durGap := func(t Obj, i int) float64 {
		locD := numOr(t["duration"], 0)
		plD := 0.0
		if i-1 >= 0 && i-1 < len(smeta) {
			plD = smeta[i-1].Duration
		}
		if locD <= 0 || plD <= 0 {
			return 999.0
		}
		d := locD - plD
		if d < 0 {
			d = -d
		}
		return d
	}
	cost := func(t Obj, i int) (float64, int) {
		exact := 1
		if verifySongKey(str(t["title"])) == verifySongKey(songs[i-1]) {
			exact = 0
		}
		g := durGap(t, i)
		if g > 999 {
			g = 999
		}
		return g, exact
	}
	slotOf := func(i int) Obj {
		d := Obj{"no": i, "title": songs[i-1], "song_id": "", "duration": 0.0, "how": "duration"}
		if i-1 >= 0 && i-1 < len(smeta) {
			d["song_id"] = smeta[i-1].ID
			d["duration"] = smeta[i-1].Duration
		}
		return d
	}
	byID := map[string]Obj{}
	for _, t := range loc {
		byID[str(t["id"])] = t
	}
	for _, t := range loc {
		cur, ok := out[str(t["id"])]
		curNo := 0
		if ok {
			curNo = int(numOr(cur["no"], 0))
		}
		bestNo := curNo
		var bestCost *[2]float64
		if curNo > 0 {
			g, exact := cost(t, curNo)
			bestCost = &[2]float64{g, float64(exact)}
		}
		for i := 1; i <= len(songs); i++ {
			if i == curNo || durGap(t, i) > 8 {
				continue
			}
			if !similarTitle(str(t["title"]), songs[i-1]) {
				continue
			}
			g, exact := cost(t, i)
			c := [2]float64{g, float64(exact)}
			if bestCost != nil && !(c[0] < bestCost[0] || (c[0] == bestCost[0] && c[1] < bestCost[1])) {
				continue
			}
			if other, ok := owner[i]; ok && other != str(t["id"]) {
				o, ok2 := byID[other]
				if !ok2 {
					continue
				}
				if curNo == 0 {
					continue
				}
				og, oexact := cost(o, curNo)
				cg, cexact := cost(o, i)
				if !(og < cg || (og == cg && float64(oexact) < float64(cexact))) {
					continue
				}
				out[other] = slotOf(curNo)
				owner[curNo] = other
			}
			bestNo, bestCost = i, &c
			owner[i] = str(t["id"])
		}
		if bestNo > 0 && bestNo != curNo {
			out[str(t["id"])] = slotOf(bestNo)
			if curNo > 0 && owner[curNo] == str(t["id"]) {
				delete(owner, curNo)
			}
			owner[bestNo] = str(t["id"])
			changed++
		}
	}
	return changed
}

// versionFit 等价 albummeta.version_fit。
func versionFit(tracks []Obj, meta Obj, durTol, durRatio float64) Obj {
	if durTol <= 0 {
		durTol = 3.0
	}
	if durRatio <= 0 {
		durRatio = 0.04
	}
	var songs []string
	if list, ok := meta["songs"].([]interface{}); ok {
		for _, x := range list {
			songs = append(songs, str(x))
		}
	}
	titles := make([]string, 0, len(tracks))
	for _, t := range tracks {
		ti := str(t["title"])
		if ti == "" {
			ti = str(t["name"])
		}
		titles = append(titles, ti)
	}
	base := Obj{"kind": "none", "mapped": 0, "local": len(titles), "remote": len(songs),
		"order_ok": false, "prefix": 0, "dur_ok": false, "dur_bad": []interface{}{}, "ratio": 0.0}
	if len(songs) == 0 || len(titles) == 0 {
		return base
	}
	smap, _ := trackSlotMap(tracks, meta)
	var smeta []SongMeta
	if list, ok := meta["songs_meta"].([]interface{}); ok {
		for _, x := range list {
			m, _ := x.(Obj)
			if m == nil {
				if mm, ok2 := x.(map[string]interface{}); ok2 {
					m = Obj(mm)
				}
			}
			if m == nil {
				continue
			}
			smeta = append(smeta, SongMeta{ID: str(m["id"]), Name: str(m["name"]),
				Duration: numOr(m["duration"], 0)})
		}
	}
	noOf := func(t Obj) int {
		s := strings.TrimLeft(str(t["track_no"]), "0")
		if s == "" {
			return 0
		}
		n, err := strconv.Atoi(s)
		if err != nil {
			return 0
		}
		return n
	}
	seq := make([]Obj, len(tracks))
	copy(seq, tracks)
	sort.SliceStable(seq, func(i, j int) bool {
		ni, nj := noOf(seq[i]), noOf(seq[j])
		if ni != nj {
			return ni < nj
		}
		return str(seq[i]["title"]) < str(seq[j]["title"])
	})
	var nos []int
	for _, t := range seq {
		slot, ok := smap[str(t["id"])]
		if ok {
			nos = append(nos, int(numOr(slot["no"], 0)))
		} else {
			nos = append(nos, 0)
		}
	}
	mapped := 0
	for _, n := range nos {
		if n > 0 {
			mapped++
		}
	}
	orderOK := true
	for i := 0; i+1 < len(nos); i++ {
		if nos[i] > 0 && nos[i+1] > 0 && !(nos[i] < nos[i+1]) {
			orderOK = false
			break
		}
	}
	prefix := 0
	for _, n := range nos {
		if n == prefix+1 {
			prefix++
		} else {
			break
		}
	}
	var durBad []interface{}
	durChecked := 0
	for i, t := range seq {
		n := nos[i]
		if n == 0 {
			continue
		}
		dur := numOr(t["duration"], 0)
		ref := 0.0
		if n >= 1 && n <= len(smeta) {
			ref = smeta[n-1].Duration
		}
		if dur > 0 && ref > 0 {
			durChecked++
			tol := durTol
			if ref*durRatio > tol {
				tol = ref * durRatio
			}
			diff := dur - ref
			if diff < 0 {
				diff = -diff
			}
			if diff > tol {
				name := str(t["title"])
				if name == "" {
					name = str(t["name"])
				}
				durBad = append(durBad, fmt.Sprintf("%s（本地 %.0fs / 平台 %.0fs）", name, dur, ref))
			}
		}
	}
	if len(durBad) > 8 {
		durBad = durBad[:8]
	}
	durOK := durChecked > 0 && len(durBad) == 0
	den := len(titles)
	if den < 1 {
		den = 1
	}
	ratio := float64(mapped) / float64(den)
	kind := ""
	switch {
	case mapped < len(titles):
		if len(titles) > len(songs) {
			kind = "extra"
		} else {
			kind = "diff"
		}
	case len(songs) == len(titles):
		if orderOK && durOK {
			kind = "exact"
		} else if len(durBad) > 0 {
			kind = "dur"
		} else {
			kind = "diff"
		}
	case len(songs) > len(titles):
		if orderOK && prefix >= len(titles)-1 && durOK {
			kind = "subset"
		} else {
			kind = "diff"
		}
	default:
		kind = "extra"
	}
	res := Obj{"kind": kind, "mapped": mapped, "local": len(titles), "remote": len(songs),
		"order_ok": orderOK, "prefix": prefix, "dur_ok": durOK,
		"dur_bad": durBad, "ratio": roundN(ratio, 3)}
	if len(titles) > len(songs) {
		res["extra"] = len(titles) - len(songs)
	} else {
		res["extra"] = 0
	}
	return res
}

// ---------- 库 ----------
