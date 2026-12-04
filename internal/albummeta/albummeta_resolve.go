package albummeta

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

// OverlapTitles 等价 albummeta._overlap → (命中数, 本地命中率, 平台覆盖率)
func OverlapTitles(localTitles, remoteTitles []string) (int, float64, float64) {
	var loc, rem []string
	for _, t := range localTitles {
		if k := AlbumMetaKey(t); k != "" {
			loc = append(loc, k)
		}
	}
	for _, t := range remoteTitles {
		if k := AlbumMetaKey(t); k != "" {
			rem = append(rem, k)
		}
	}
	if len(loc) == 0 || len(rem) == 0 {
		return 0, 0.0, 0.0
	}
	usedLoc := make([]bool, len(loc))
	usedRem := make([]bool, len(rem))
	hit := 0
	// 先全局消费精确匹配，避免前面的模糊匹配抢走后面条目的唯一精确槽位。
	for i, a := range loc {
		for j, b := range rem {
			if !usedRem[j] && a == b {
				usedLoc[i], usedRem[j] = true, true
				hit++
				break
			}
		}
	}
	for i, a := range loc {
		if usedLoc[i] {
			continue
		}
		for j, b := range rem {
			if usedRem[j] {
				continue
			}
			if runeLen(a) >= 3 && runeLen(b) >= 3 && (strings.Contains(a, b) || strings.Contains(b, a)) {
				usedLoc[i], usedRem[j] = true, true
				hit++
				break
			}
		}
	}
	return hit, float64(hit) / float64(len(loc)), float64(hit) / float64(len(rem))
}

func UniqAlbumsByName(cands []AlbumItem) []AlbumItem {
	var out []AlbumItem
	seen := map[string]bool{}
	for _, c := range cands {
		if c.ID == "" {
			continue
		}
		k := fmt.Sprintf("%s\x00%s\x00%s\x00%d", c.Source, AlbumMetaKey(c.Name), core.NormKey(c.Artist), c.Year)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, c)
	}
	return out
}

func AlbumPlatformAllowed(platforms []string, source string) bool {
	if len(platforms) == 0 {
		return true
	}
	for _, p := range platforms {
		if p == source {
			return true
		}
	}
	return false
}

func OrDefaultInt(v, def int) int {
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
	hint := scan.CleanAlbumName(albumHint)
	if trackCount == 0 {
		trackCount = len(localTitles)
	}
	if limit <= 0 {
		limit = 8
	}
	if detailTop <= 0 {
		detailTop = 16
	}
	allow := func(src string) bool { return AlbumPlatformAllowed(platforms, src) }
	var cands []AlbumItem
	if allow("网易云") {
		cands = append(cands, AlbumSearch(cfg, artist, hint, limit)...)
	}
	if allow("QQ音乐") {
		cands = append(cands, qqArtistAlbums(cfg, artist, 0)...)
	}
	if len(cands) == 0 && allow("QQ音乐") {
		cands = append(cands, qqAlbumSearch(cfg, strings.TrimSpace(hint+" "+artist), limit)...)
	}
	if len(cands) == 0 {
		return nil
	}
	cands = UniqAlbumsByName(cands)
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
		nameS := core.PSim(hint, c.Name)
		if v := core.PSim(AlbumMetaKey(hint), AlbumMetaKey(c.Name)); v > nameS {
			nameS = v
		}
		artS := 0.5
		if artist != "" {
			artS = core.PSim(artist, c.Artist)
		}
		if nameS < 0.6 && !(nameS >= 0.5 && artS >= 0.9) {
			continue
		}
		list = append(list, scored{AlbumItem: c, nameScore: core.RoundN(nameS, 3), artistScore: core.RoundN(artS, 3)})
	}
	sort.SliceStable(list, func(i, j int) bool {
		si := list[i].nameScore*0.7 + list[i].artistScore*0.3
		sj := list[j].nameScore*0.7 + list[j].artistScore*0.3
		return si > sj
	})
	var top []scored
	nameCnt := map[string]int{}
	for _, c := range list {
		k := AlbumMetaKey(c.Name)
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
				det := DetailCached(cfg, c.Source, c.ID)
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
			hit, locRate, remRate = OverlapTitles(localTitles, songs)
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
				if k := AlbumMetaKey(t); k != "" {
					loc[k] = true
				}
			}
			remMap := map[string]string{}
			for _, s := range songs {
				if k := AlbumMetaKey(s); k != "" {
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
				kt := AlbumMetaKey(t)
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
			"size_score": core.RoundN(sScore, 2), "title_hits": hit, "title_rate": core.RoundN(locRate, 3),
			"coverage": core.RoundN(remRate, 3), "score": core.RoundN(score, 3),
			"songs_sample": core.ToAnySlice(limitStrings(songs, 12)), "songs": core.ToAnySlice(songs),
			"songs_meta":        SongsMetaAny(songsMeta),
			"songs_only_remote": core.ToAnySlice(limitStrings(missing, 12)),
			"songs_only_local":  core.ToAnySlice(limitStrings(extra, 12)),
			"has_detail":        len(songs) > 0,
			"sources":           []interface{}{c.Source},
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return core.NumOr(out[i]["score"], 0) > core.NumOr(out[j]["score"], 0) })
	bestRate := 0.0
	for _, v := range out {
		if r := core.NumOr(v["title_rate"], 0); r > bestRate {
			bestRate = r
		}
	}
	if len(out) == 0 || bestRate < 0.5 {
		fb := TrackMatchCandidates(cfg, artist, localTitles, trackCount, 12, 8, platforms)
		have := map[string]bool{}
		for _, v := range out {
			have[core.Str(v["source"])+"\x00"+core.Str(v["id"])] = true
		}
		for _, v := range fb {
			if have[core.Str(v["source"])+"\x00"+core.Str(v["id"])] {
				continue
			}
			ns := core.PSim(hint, core.Str(v["name"]))
			if x := core.PSim(AlbumMetaKey(hint), AlbumMetaKey(core.Str(v["name"]))); x > ns {
				ns = x
			}
			v["name_score"] = core.RoundN(ns, 3)
			out = append(out, v)
		}
		sort.SliceStable(out, func(i, j int) bool {
			return core.NumOr(out[i]["score"], 0) > core.NumOr(out[j]["score"], 0)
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
			n := int(core.NumOr(v["tracks_total"], 0))
			rate := core.NumOr(v["title_rate"], 0)
			nameS := core.NumOr(v["name_score"], 0)
			hasDetail, _ := v["has_detail"].(bool)
			if n > 0 && n >= lo && n <= hi && (rate > 0 || nameS >= 0.6) {
				keep = append(keep, v)
			} else if (n == 0 || !hasDetail) && nameS >= 0.7 && core.NumOr(v["artist_score"], 0) >= 0.9 {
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

func SongsMetaAny(list []SongMeta) []interface{} {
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
			if AlbumMetaKey(core.Str(m["name"])) == AlbumMetaKey(core.Str(it["name"])) &&
				int(core.NumOr(m["tracks_total"], 0)) == int(core.NumOr(it["tracks_total"], 0)) &&
				int(core.NumOr(it["tracks_total"], 0)) != 0 {
				srcs, _ := m["sources"].([]interface{})
				srcs = append(srcs, it["source"])
				if core.NumOr(it["score"], 0) > core.NumOr(m["score"], 0) {
					for k, v := range it {
						m[k] = v
					}
				}
				m["sources"] = srcs
				h1 := int(core.NumOr(m["title_hits"], 0))
				h2 := int(core.NumOr(it["title_hits"], 0))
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

// TrackMatchCandidates 等价 albummeta.track_match_candidates：按「歌手全部专辑 × 曲目表重合度」找。
func TrackMatchCandidates(cfg Obj, artist string, localTitles []string, trackCount, limit, maxDetail int, platforms []string) []Obj {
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
	var cands []AlbumItem
	if AlbumPlatformAllowed(platforms, "网易云") {
		cands = append(cands, albumSearchArtist(cfg, artist, limit)...)
	}
	if AlbumPlatformAllowed(platforms, "QQ音乐") {
		cands = append(cands, qqArtistAlbums(cfg, artist, 0)...)
		cands = append(cands, qqAlbumSearch(cfg, artist, 8)...)
	}
	var out []Obj
	seen := map[string]bool{}
	for _, c := range cands {
		if c.ID == "" || !AlbumPlatformAllowed(platforms, c.Source) {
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
		det := DetailCached(cfg, c.Source, c.ID)
		if det == nil || len(det.Songs) == 0 {
			continue
		}
		hit, locRate, remRate := OverlapTitles(titles, det.Songs)
		if hit < 2 || locRate < 0.55 {
			continue
		}
		size = det.Size
		if size == 0 {
			size = len(det.Songs)
		}
		sScore := sizeScore(trackCount, size)
		artS := core.PSim(artist, det.Artist)
		if artS == 0 {
			artS = core.PSim(artist, c.Artist)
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
			"tracks_total": size, "name_score": 0.0, "artist_score": core.RoundN(artS, 3),
			"size_score": core.RoundN(sScore, 2), "title_hits": hit, "title_rate": core.RoundN(locRate, 3),
			"coverage":     core.RoundN(remRate, 3),
			"score":        core.RoundN(locRate*0.70+artS*0.20+sScore*0.10, 3),
			"songs_sample": core.ToAnySlice(limitStrings(det.Songs, 12)), "songs": core.ToAnySlice(det.Songs),
			"songs_meta":        SongsMetaAny(det.SongsMeta),
			"songs_only_remote": []interface{}{}, "songs_only_local": []interface{}{},
			"has_detail": true, "match_by": "tracks", "sources": []interface{}{c.Source},
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return core.NumOr(out[i]["score"], 0) > core.NumOr(out[j]["score"], 0) })
	return out
}

// resolvePy 等价 albummeta.resolve：给出 auto / auto_version / review / none 三档。
func resolvePy(cfg Obj, artist, albumHint string, trackCount int, localTitles []string) Obj {
	hint := scan.CleanAlbumName(albumHint)
	versions := albumVersionsPy(cfg, artist, hint, localTitles, trackCount, 8, 16, nil)
	if len(versions) == 0 {
		return nil
	}
	best := versions[0]
	byTracks := core.Str(best["match_by"]) == "tracks"
	if !byTracks && core.NumOr(best["name_score"], 0) < 0.72 {
		return nil
	}
	if artist != "" && core.NumOr(best["artist_score"], 0) < 0.35 {
		return nil
	}
	// 注：Python 里 second 只参与「review 内部置信度」判断，两个分支的结论都是 review，
	// 所以这里不再单独保留该变量（结果与老版一致）。
	diff := int(core.NumOr(best["tracks_total"], 0)) - trackCount
	if diff < 0 {
		diff = -diff
	}
	hasDetail, _ := best["has_detail"].(bool)
	state := "review"
	if byTracks {
		if core.NumOr(best["title_rate"], 0) >= 0.85 && diff <= 2 {
			state = "auto"
		} else {
			state = "auto_version"
		}
	} else if !hasDetail {
		if core.NumOr(best["name_score"], 0) >= 0.95 &&
			(artist == "" || core.NumOr(best["artist_score"], 0) >= 0.7) {
			state = "auto"
		}
	} else if core.NumOr(best["name_score"], 0) >= 0.85 &&
		(artist == "" || core.NumOr(best["artist_score"], 0) >= 0.6) &&
		core.NumOr(best["title_rate"], 0) >= 0.7 && diff <= 2 {
		state = "auto"
	} else if core.NumOr(best["title_rate"], 0) >= 0.7 {
		state = "auto_version"
	}
	var alts []interface{}
	for i, v := range versions {
		if i >= 4 {
			break
		}
		alts = append(alts, Obj{"name": core.Str(v["name"]), "source": core.Str(v["source"]),
			"year": core.NumOr(v["year"], 0), "tracks_total": core.NumOr(v["tracks_total"], 0),
			"id": core.Str(v["id"]), "score": core.NumOr(v["score"], 0),
			"title_hits": core.NumOr(v["title_hits"], 0), "title_rate": core.NumOr(v["title_rate"], 0)})
	}
	webArtist := core.Str(best["artist"])
	if webArtist == "" {
		webArtist = artist
	}
	return Obj{
		"name": core.Str(best["name"]), "artist": webArtist, "year": core.NumOr(best["year"], 0),
		"source": core.Str(best["source"]), "id": core.Str(best["id"]),
		"tracks_total": core.NumOr(best["tracks_total"], 0),
		"songs":        best["songs"], "songs_meta": best["songs_meta"],
		"score": core.NumOr(best["score"], 0), "name_score": core.NumOr(best["name_score"], 0),
		"title_hits": core.NumOr(best["title_hits"], 0), "title_rate": core.NumOr(best["title_rate"], 0),
		"version_count": len(versions), "match_by": core.OrDefault(core.Str(best["match_by"]), "name"),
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
	ka, kb := core.VerifySongKey(a), core.VerifySongKey(b)
	if ka == "" || kb == "" {
		return false
	}
	if ka == kb {
		return true
	}
	baseA, baseB := core.VerifySongKey(splitBracketHead(a)), core.VerifySongKey(splitBracketHead(b))
	if baseA != "" && baseA == baseB && runeLen(ka) >= 4 && runeLen(kb) >= 4 {
		return true
	}
	if runeLen(ka) >= 4 && runeLen(kb) >= 4 {
		return core.PSim(ka, kb) >= 0.86 || (baseA != "" && baseA == baseB)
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

// TrackSlotMap 等价 albummeta.track_slot_map：本地曲目对到平台曲目表槽位。
func TrackSlotMap(tracks []Obj, meta Obj) (map[string]Obj, string) {
	var songs []string
	if list, ok := meta["songs"].([]interface{}); ok {
		for _, x := range list {
			songs = append(songs, core.Str(x))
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
			smeta = append(smeta, SongMeta{ID: core.Str(m["id"]), Name: core.Str(m["name"]),
				Duration: core.NumOr(m["duration"], 0)})
		}
	}
	slots := map[string][]int{}
	for i, s := range songs {
		if k := core.VerifySongKey(s); k != "" {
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
		s := strings.TrimLeft(core.Str(t["track_no"]), "0")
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
		return core.Str(seq[i]["title"]) < core.Str(seq[j]["title"])
	})
	var aElems, bElems []string
	for i, t := range seq {
		k := core.VerifySongKey(core.Str(t["title"]))
		if k == "" {
			k = strconv.Itoa(i)
		}
		aElems = append(aElems, k)
	}
	for i, s := range songs {
		k := core.VerifySongKey(s)
		if k == "" {
			k = strconv.Itoa(i)
		}
		bElems = append(bElems, k)
	}
	for _, blk := range core.PyBlocks(aElems, bElems) {
		for k := 0; k < blk[2]; k++ {
			t := seq[blk[0]+k]
			i := blk[1] + k + 1
			out[core.Str(t["id"])] = info(i, "strong")
			used[i] = true
			strong++
		}
	}
	for _, t := range seq {
		if _, ok := out[core.Str(t["id"])]; ok {
			continue
		}
		for i, s := range songs {
			n := i + 1
			if used[n] {
				continue
			}
			if similarTitle(core.Str(t["title"]), s) {
				out[core.Str(t["id"])] = info(n, "weak")
				used[n] = true
				weak++
				break
			}
		}
	}
	for _, t := range seq {
		if _, ok := out[core.Str(t["id"])]; ok {
			continue
		}
		var cand []int
		for _, i := range slots[core.VerifySongKey(core.Str(t["title"]))] {
			if !used[i] {
				cand = append(cand, i)
			}
		}
		if len(cand) == 1 {
			n := cand[0]
			out[core.Str(t["id"])] = info(n, "weak")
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
		if s, ok := out[core.Str(t["id"])]; ok {
			owner[int(core.NumOr(s["no"], 0))] = core.Str(t["id"])
		}
	}
	durGap := func(t Obj, i int) float64 {
		locD := core.NumOr(t["duration"], 0)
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
		if core.VerifySongKey(core.Str(t["title"])) == core.VerifySongKey(songs[i-1]) {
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
		byID[core.Str(t["id"])] = t
	}
	for _, t := range loc {
		id := core.Str(t["id"])
		cur, ok := out[id]
		curNo := 0
		if ok {
			curNo = int(core.NumOr(cur["no"], 0))
		}
		bestNo := curNo
		bestSwap := ""
		var bestCost *[2]float64
		if curNo > 0 {
			g, exact := cost(t, curNo)
			bestCost = &[2]float64{g, float64(exact)}
		}
		// 扫描阶段只记录最佳方案；若边扫描边交换，后续候选会基于已被污染的
		// owner/out 继续计算，最终可能把两个本地曲目写到同一个平台槽位。
		for i := 1; i <= len(songs); i++ {
			if i == curNo || durGap(t, i) > 8 {
				continue
			}
			if !similarTitle(core.Str(t["title"]), songs[i-1]) {
				continue
			}
			g, exact := cost(t, i)
			c := [2]float64{g, float64(exact)}
			if bestCost != nil && !(c[0] < bestCost[0] || (c[0] == bestCost[0] && c[1] < bestCost[1])) {
				continue
			}
			swap := ""
			if other, ok := owner[i]; ok && other != id {
				o, ok2 := byID[other]
				if !ok2 || curNo == 0 {
					continue
				}
				og, oexact := cost(o, curNo)
				cg, cexact := cost(o, i)
				if !(og < cg || (og == cg && float64(oexact) < float64(cexact))) {
					continue
				}
				swap = other
			}
			bestNo, bestCost, bestSwap = i, &c, swap
		}
		if bestNo > 0 && bestNo != curNo {
			if bestSwap != "" {
				out[bestSwap] = slotOf(curNo)
				owner[curNo] = bestSwap
			} else if curNo > 0 && owner[curNo] == id {
				delete(owner, curNo)
			}
			out[id] = slotOf(bestNo)
			owner[bestNo] = id
			changed++
		}
	}
	return changed
}

// VersionFit 等价 albummeta.version_fit。
func VersionFit(tracks []Obj, meta Obj, durTol, durRatio float64) Obj {
	if durTol <= 0 {
		durTol = 3.0
	}
	if durRatio <= 0 {
		durRatio = 0.04
	}
	var songs []string
	if list, ok := meta["songs"].([]interface{}); ok {
		for _, x := range list {
			songs = append(songs, core.Str(x))
		}
	}
	titles := make([]string, 0, len(tracks))
	for _, t := range tracks {
		ti := core.Str(t["title"])
		if ti == "" {
			ti = core.Str(t["name"])
		}
		titles = append(titles, ti)
	}
	base := Obj{"kind": "none", "mapped": 0, "local": len(titles), "remote": len(songs),
		"order_ok": false, "prefix": 0, "dur_ok": false, "dur_bad": []interface{}{}, "ratio": 0.0}
	if len(songs) == 0 || len(titles) == 0 {
		return base
	}
	smap, _ := TrackSlotMap(tracks, meta)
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
			smeta = append(smeta, SongMeta{ID: core.Str(m["id"]), Name: core.Str(m["name"]),
				Duration: core.NumOr(m["duration"], 0)})
		}
	}
	noOf := func(t Obj) int {
		s := strings.TrimLeft(core.Str(t["track_no"]), "0")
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
		return core.Str(seq[i]["title"]) < core.Str(seq[j]["title"])
	})
	var nos []int
	for _, t := range seq {
		slot, ok := smap[core.Str(t["id"])]
		if ok {
			nos = append(nos, int(core.NumOr(slot["no"], 0)))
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
		dur := core.NumOr(t["duration"], 0)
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
				name := core.Str(t["title"])
				if name == "" {
					name = core.Str(t["name"])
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
		"dur_bad": durBad, "ratio": core.RoundN(ratio, 3)}
	if len(titles) > len(songs) {
		res["extra"] = len(titles) - len(songs)
	} else {
		res["extra"] = 0
	}
	return res
}

// ---------- 库 ----------
