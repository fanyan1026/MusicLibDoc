package scan

import (
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func parseArtist(raw string) ArtistInfo {
	raw = strings.TrimSpace(raw)
	if raw == "" || otherNames[core.NormKey(raw)] {
		return ArtistInfo{"其他", core.NormKey("其他"), raw, []string{}, "other", 0}
	}
	if variousNames[core.NormKey(raw)] {
		return ArtistInfo{"群星", core.NormKey("群星"), raw, []string{}, "various", 0}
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
	if variousNames[core.NormKey(main)] {
		return ArtistInfo{"群星", core.NormKey("群星"), raw, []string{}, "various", 0}
	}
	if otherNames[core.NormKey(main)] {
		main = "其他"
	}
	feat := []string{}
	if len(parts) > 1 {
		feat = append(feat, parts[1:]...)
	}
	for _, chunk := range featCutRe.Split(rest, -1) {
		for _, p := range artistSepRe.Split(chunk, -1) {
			p = strings.Trim(p, " \t-—_·")
			if p == "" {
				continue
			}
			dup := false
			for _, f := range feat {
				if core.NormKey(f) == core.NormKey(p) {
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
	return ArtistInfo{main, core.NormKey(main), raw, feat, Kind, 0}
}

// ArtistNormKey 先做繁转简再归一，保证「張學友」和「张学友」落到同一个 key。
// 再统一常见乐队后缀和英文冠词：「黑豹 / 黑豹乐队」「Beyond / The Beyond」
// 会落到同一个 key。中英文名、艺名这种字面完全无关的写法没有可靠规律，
// 只能靠 config.json 里的 artist_aliases 手工合并。
func ArtistNormKey(s string) string {
	k := groupKey(core.ToSimplified(strings.TrimSpace(s)))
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
	for _, raw := range core.ParseStringList(store.LoadConfig()["artist_aliases"]) {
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
		m[ArtistNormKey(alias)] = canonical
		m[ArtistNormKey(canonical)] = canonical
	}
	return m
}

func ArtistMainOf(raw string) string {
	return parseArtist(raw).Main
}

func ArtistFeatOf(raw string) []string {
	return parseArtist(raw).Feat
}

func canonicalArtistName(name string, aliases map[string]string) string {
	key := ArtistNormKey(name)
	if c := aliases[key]; c != "" {
		return c
	}
	return strings.TrimSpace(name)
}

func AlbumArtistOf(tracks []Obj, aliases map[string]string) ArtistInfo {
	// 真实 AlbumArtist 标签优先。以前这里直接拿每首曲目的演唱者投票，
	// 同一张合集里只要主唱占比高，就会把整张专辑挂到错误的歌手名下。
	tagCounts := map[string]int{}
	tagDisplay := map[string]string{}
	tagTotal := 0
	for _, t := range tracks {
		tag := strings.TrimSpace(core.Str(t["album_artist_tag"]))
		if tag == "" {
			continue
		}
		main := canonicalArtistName(parseArtist(tag).Main, aliases)
		k := ArtistNormKey(main)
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
		if topKey == ArtistNormKey("群星") {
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
		main := strings.TrimSpace(core.Str(t["artist_main"]))
		if main == "" {
			p := parseArtist(core.Str(t["artist"]))
			if core.Str(t["artist"]) == "" {
				p = parseArtist(core.Str(t["album_artist"]))
			}
			main = p.Main
		}
		main = canonicalArtistName(main, aliases)
		k := ArtistNormKey(main)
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
		return ArtistInfo{"其他", ArtistNormKey("其他"), "", []string{}, "other", 0}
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
		return ArtistInfo{"群星", ArtistNormKey("群星"), "", []string{}, "various", share}
	}
	if topKey == ArtistNormKey("群星") {
		return ArtistInfo{"群星", topKey, "", []string{}, "various", share}
	}
	if topKey == ArtistNormKey("其他") && distinct > 1 {
		return ArtistInfo{"其他", topKey, "", []string{}, "other", share}
	}
	if topKey == ArtistNormKey("其他") {
		Kind = "other"
	}
	main := display[topKey]
	if main == "" {
		main = "其他"
	}
	return ArtistInfo{main, topKey, "", []string{}, Kind, share}
}

// normalizeFallbackAlbumNames 在生成 album_id 之前，把同一目录内走「未分类专辑」
// 兜底名的曲目归并到该目录的真实专辑名。
//
// 背景：album_id 由 album_dir + album_name 分组决定。同一目录下部分曲目有 album
// 标签（《25》），个别缺标签的曲目被 AlbumDisplayName 标成「未分类专辑（目录名）」，
// 于是生成两个 album_id、页面拆成两张卡；即便给两组选了同一个平台版本，底层
// album_id 仍不同。这里从源头把兜底名统一到真实名，而不是只在视图层遮掩。
//
// 安全边界：
//   - 只在同目录内既有兜底名、又有真实名时才归并；
//   - 真实名取该目录曲目数最多者（缺标签曲目是少数派）；
//   - 一个目录下确有两张不同真实专辑时不动，避免误合并。
func normalizeFallbackAlbumNames(tracks []Obj) {
	byDir := map[string][]Obj{}
	order := []string{}
	for _, t := range tracks {
		dir := core.Str(t["album_dir"])
		if dir == "" {
			continue
		}
		if _, ok := byDir[dir]; !ok {
			order = append(order, dir)
		}
		byDir[dir] = append(byDir[dir], t)
	}
	for _, dir := range order {
		items := byDir[dir]
		realCount := map[string]int{}
		for _, t := range items {
			name := core.Str(t["album_name"])
			if name == "" || strings.HasPrefix(name, "未分类专辑") {
				continue
			}
			realCount[name]++
		}
		if len(realCount) == 0 {
			// 整个目录都是兜底名：它们本来就聚成一组，无需归并。
			continue
		}
		target, best := "", 0
		for name, n := range realCount {
			if n > best || (n == best && name < target) {
				target, best = name, n
			}
		}
		for _, t := range items {
			name := core.Str(t["album_name"])
			if name == "" || strings.HasPrefix(name, "未分类专辑") {
				t["album_name"] = target
				t["album_display"] = target
			}
		}
	}
}

func assignAlbumArtists(tracks []Obj) {
	aliases := loadArtistAliasMap()
	normalizeFallbackAlbumNames(tracks)
	groups := map[string][]Obj{}
	order := []string{}
	for _, t := range tracks {
		key := core.Str(t["album_dir"]) + "\x00" + core.Str(t["album_name"])
		if _, ok := groups[key]; !ok {
			order = append(order, key)
		}
		groups[key] = append(groups[key], t)
	}
	for _, key := range order {
		items := groups[key]
		a := AlbumArtistOf(items, aliases)
		aid := shortHash(groupKey(a.Key))
		albumName := core.Str(items[0]["album_name"])
		alb := shortHash(groupKey(a.Key) + "|" + groupKey(albumName))
		hasAlbumArtistTag := false
		for _, t := range items {
			if strings.TrimSpace(core.Str(t["album_artist_tag"])) != "" {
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
