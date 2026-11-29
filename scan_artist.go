package main

import (
	"strings"
)

func parseArtist(raw string) ArtistInfo {
	raw = strings.TrimSpace(raw)
	if raw == "" || otherNames[normKey(raw)] {
		return ArtistInfo{"其他", normKey("其他"), raw, []string{}, "other", 0}
	}
	if variousNames[normKey(raw)] {
		return ArtistInfo{"群星", normKey("群星"), raw, []string{}, "various", 0}
	}
	head := featCutRe.Split(raw, -1)[0]
	if head == "" {
		head = raw
	}
	rest := raw
	if len(head) <= len(raw) {
		rest = raw[len(head):]
	}
	parts := []string{}
	for _, p := range artistSepRe.Split(head, -1) {
		if t := strings.TrimSpace(p); t != "" {
			parts = append(parts, t)
		}
	}
	main := raw
	if len(parts) > 0 {
		main = parts[0]
	}
	main = strings.Trim(main, " \t-—_·")
	if main == "" {
		main = raw
	}
	if variousNames[normKey(main)] {
		return ArtistInfo{"群星", normKey("群星"), raw, []string{}, "various", 0}
	}
	if otherNames[normKey(main)] {
		main = "其他"
	}
	feat := []string{}
	for _, p := range parts {
		if len(feat) == 0 {
			continue
		}
		feat = append(feat, p)
	}
	// 上面这段按 parts[1:] 取 feat
	if len(parts) > 1 {
		feat = []string{}
		for _, p := range parts[1:] {
			feat = append(feat, p)
		}
	}
	for _, chunk := range featCutRe.Split(rest, -1) {
		for _, p := range artistSepRe.Split(chunk, -1) {
			p = strings.Trim(p, " \t-—_·")
			if p == "" {
				continue
			}
			dup := false
			for _, f := range feat {
				if normKey(f) == normKey(p) {
					dup = true
					break
				}
			}
			if !dup {
				feat = append(feat, p)
			}
		}
	}
	Kind := "normal"
	if main == "群星" {
		Kind = "various"
	} else if main == "其他" {
		Kind = "other"
	}
	return ArtistInfo{main, normKey(main), raw, feat, Kind, 0}
}

// artistNormKey 先做繁转简再归一，保证「張學友」和「张学友」落到同一个 key。
// 再统一常见乐队后缀和英文冠词：「黑豹 / 黑豹乐队」「Beyond / The Beyond」
// 会落到同一个 key。中英文名、艺名这种字面完全无关的写法没有可靠规律，
// 只能靠 config.json 里的 artist_aliases 手工合并。
func artistNormKey(s string) string {
	k := groupKey(toSimplified(strings.TrimSpace(s)))
	for {
		changed := false
		if strings.HasPrefix(k, "the") && len([]rune(k)) > 3 {
			k = strings.TrimPrefix(k, "the")
			changed = true
		}
		for _, suffix := range []string{"乐队组合", "乐团组合", "合唱团", "乐队", "乐团", "组合", "band", "group", "orchestra"} {
			if strings.HasSuffix(k, suffix) && len([]rune(k)) > len([]rune(suffix)) {
				k = strings.TrimSuffix(k, suffix)
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	return k
}

func loadArtistAliasMap() map[string]string {
	m := map[string]string{}
	for _, raw := range parseStringList(loadConfig()["artist_aliases"]) {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		idx := strings.IndexAny(line, "=＝")
		if idx <= 0 {
			continue
		}
		alias := strings.TrimSpace(strings.Trim(line[:idx], " \t-—_·"))
		canonical := strings.TrimSpace(strings.Trim(line[idx+1:], " \t-—_·"))
		if alias == "" || canonical == "" {
			continue
		}
		m[artistNormKey(alias)] = canonical
		m[artistNormKey(canonical)] = canonical
	}
	return m
}

func canonicalArtistName(name string, aliases map[string]string) string {
	key := artistNormKey(name)
	if c := aliases[key]; c != "" {
		return c
	}
	return strings.TrimSpace(name)
}

func albumArtistOf(tracks []Obj, aliases map[string]string) ArtistInfo {
	// 真实 AlbumArtist 标签优先。以前这里直接拿每首曲目的演唱者投票，
	// 同一张合集里只要主唱占比高，就会把整张专辑挂到错误的歌手名下。
	tagCounts := map[string]int{}
	tagDisplay := map[string]string{}
	tagTotal := 0
	for _, t := range tracks {
		tag := strings.TrimSpace(str(t["album_artist_tag"]))
		if tag == "" {
			continue
		}
		main := canonicalArtistName(parseArtist(tag).Main, aliases)
		k := artistNormKey(main)
		if k == "" {
			continue
		}
		tagCounts[k]++
		tagTotal++
		if _, ok := tagDisplay[k]; !ok {
			tagDisplay[k] = main
		}
	}
	if tagTotal > 0 {
		topKey, topN := "", 0
		for k, n := range tagCounts {
			if n > topN || (n == topN && k < topKey) {
				topKey, topN = k, n
			}
		}
		share := float64(topN) / float64(tagTotal)
		if topKey == artistNormKey("群星") {
			return ArtistInfo{"群星", topKey, "", []string{}, "various", share}
		}
		main := tagDisplay[topKey]
		if main == "" {
			main = "其他"
		}
		Kind := "normal"
		if main == "其他" {
			Kind = "other"
		}
		return ArtistInfo{main, topKey, "", []string{}, Kind, share}
	}

	counts := map[string]int{}
	display := map[string]string{}
	total := 0
	for _, t := range tracks {
		main := strings.TrimSpace(str(t["artist_main"]))
		if main == "" {
			p := parseArtist(str(t["artist"]))
			if str(t["artist"]) == "" {
				p = parseArtist(str(t["album_artist"]))
			}
			main = p.Main
		}
		main = canonicalArtistName(main, aliases)
		k := artistNormKey(main)
		if k == "" {
			continue
		}
		counts[k]++
		total++
		if _, ok := display[k]; !ok {
			display[k] = main
		}
	}
	if total == 0 {
		return ArtistInfo{"其他", artistNormKey("其他"), "", []string{}, "other", 0}
	}
	topKey, topN := "", 0
	for k, n := range counts {
		if n > topN || (n == topN && k < topKey) {
			topKey, topN = k, n
		}
	}
	share := float64(topN) / float64(total)
	distinct := len(counts)
	Kind := "normal"
	if (distinct >= 3 && share < 0.5) || (distinct >= 2 && share < 0.25) {
		return ArtistInfo{"群星", artistNormKey("群星"), "", []string{}, "various", share}
	}
	if topKey == artistNormKey("群星") {
		return ArtistInfo{"群星", topKey, "", []string{}, "various", share}
	}
	if topKey == artistNormKey("其他") && distinct > 1 {
		return ArtistInfo{"其他", topKey, "", []string{}, "other", share}
	}
	if topKey == artistNormKey("其他") {
		Kind = "other"
	}
	main := display[topKey]
	if main == "" {
		main = "其他"
	}
	return ArtistInfo{main, topKey, "", []string{}, Kind, share}
}

func assignAlbumArtists(tracks []Obj) {
	aliases := loadArtistAliasMap()
	groups := map[string][]Obj{}
	order := []string{}
	for _, t := range tracks {
		key := str(t["album_dir"]) + "\x00" + str(t["album_name"])
		if _, ok := groups[key]; !ok {
			order = append(order, key)
		}
		groups[key] = append(groups[key], t)
	}
	for _, key := range order {
		items := groups[key]
		a := albumArtistOf(items, aliases)
		aid := shortHash(groupKey(a.Key))
		albumName := str(items[0]["album_name"])
		alb := shortHash(groupKey(a.Key) + "|" + groupKey(albumName))
		hasAlbumArtistTag := false
		for _, t := range items {
			if strings.TrimSpace(str(t["album_artist_tag"])) != "" {
				hasAlbumArtistTag = true
				break
			}
		}
		// 没有专辑艺术家标签的单轨目录按「单曲」处理，前端单独挂在歌手下面。
		single := len(items) == 1 && !hasAlbumArtistTag
		for _, t := range items {
			t["artist_id"] = aid
			t["album_id"] = alb
			t["album_artist"] = a.Main
			t["album_artist_kind"] = a.Kind
			t["album_artist_share"] = a.Share
			t["is_single"] = single
		}
	}
}
