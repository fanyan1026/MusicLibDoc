package albummeta

// 专辑版本列表：多平台同名版本汇总、打分、详情比对与按曲目数剪枝。

import (
	"sort"
	"strings"
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/naming"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// versionCand 是参与版本排序的候选专辑：平台返回的条目加上两个相似度分。
type versionCand struct {
	AlbumItem
	nameScore   float64
	artistScore float64
}

// albumVersionsPy 汇总各平台的同名专辑版本，按名称/歌手/曲目覆盖度打分排序，
// 再拉详情算标题命中率，最后按曲目数区间过滤同名版本。
func albumVersionsPy(cfg *provider.Runtime, artist, albumHint string, localTitles []string, trackCount, limit, detailTop int, platforms []string) []map[string]any {
	hint := naming.CleanAlbumName(albumHint)
	if trackCount == 0 {
		trackCount = len(localTitles)
	}
	if limit <= 0 {
		limit = 8
	}
	if detailTop <= 0 {
		detailTop = 16
	}
	cands := gatherVersionCands(cfg, artist, hint, limit, platforms)
	if len(cands) == 0 {
		return nil
	}
	list := scoreVersionCands(cands, hint, artist)
	top := topVersionCands(list, detailTop)
	details := fetchVersionDetails(cfg, top)
	out := buildVersionObjs(top, details, localTitles, trackCount, artist)
	out = sortVersionsByScore(out)
	out = appendFallbackVersions(out, cfg, artist, hint, localTitles, trackCount, platforms)
	out = pruneVersions(out, trackCount)
	return mergeSameVersion(out)
}

// gatherVersionCands 只查允许的平台；网易云查不到时用 QQ 的歌手专辑与搜索兜底。
func gatherVersionCands(cfg *provider.Runtime, artist, hint string, limit int, platforms []string) []AlbumItem {
	allow := func(src string) bool { return AlbumPlatformAllowed(platforms, src) }
	var cands []AlbumItem
	// 检索与「歌手专辑」都按注册表能力抓：网易云走归一化检索，QQ 两者都有，
	// 将来加平台只需注册能力，不用再动这段。
	for _, src := range albumSources(platforms) {
		if src.AlbumSearch != nil {
			cands = append(cands, albumSearchCached(cfg, src, artist, hint, limit)...)
		}
		if src.ArtistAlbums != nil {
			cands = append(cands, artistAlbumsCached(cfg, src, artist, 0)...)
		}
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
	}
	return cands
}

// scoreVersionCands 算名称/歌手相似度并丢掉明显不是同一张的候选。
// 名称相似度低于 0.6 时只在「名称勉强像、歌手几乎完全一致」时保留：
// 平台会把同一张专辑在不同区服写成不同的副标题。
func scoreVersionCands(cands []AlbumItem, hint, artist string) []versionCand {
	var list []versionCand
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
		list = append(list, versionCand{AlbumItem: c, nameScore: core.RoundN(nameS, 3), artistScore: core.RoundN(artS, 3)})
	}
	sort.SliceStable(list, func(i, j int) bool {
		si := list[i].nameScore*0.7 + list[i].artistScore*0.3
		sj := list[j].nameScore*0.7 + list[j].artistScore*0.3
		return si > sj
	})
	return list
}

// topVersionCands 取前 n 个，同名（规范化后）最多留 3 个：
// 平台常把同一张专辑的多个区服/版本都返回，占满名额会挤掉真正的候选。
func topVersionCands(list []versionCand, n int) []versionCand {
	var top []versionCand
	nameCnt := map[string]int{}
	for _, c := range list {
		k := AlbumMetaKey(c.Name)
		if nameCnt[k] >= 3 {
			continue
		}
		nameCnt[k]++
		top = append(top, c)
		if len(top) >= n {
			break
		}
	}
	return top
}

// fetchVersionDetails 并发取详情，最多 3 个并发，避免平台侧限流。
func fetchVersionDetails(cfg *provider.Runtime, top []versionCand) map[string]*AlbumDetail {
	details := map[string]*AlbumDetail{}
	if len(top) == 0 {
		return details
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 3)
	for _, c := range top {
		wg.Add(1)
		go func(c versionCand) {
			defer wg.Done()
			defer store.RecoverLog("专辑版本详情", nil)
			sem <- struct{}{}
			// 用 defer 释放并发槽位：DetailCached 若 panic，RecoverLog 会吞掉
			// 异常并让 goroutine 正常收尾，普通语句的 <-sem 将永远不会执行。
			defer func() { <-sem }()
			det := DetailCached(cfg, c.Source, c.ID)
			mu.Lock()
			details[c.Source+"\x00"+c.ID] = det
			mu.Unlock()
		}(c)
	}
	wg.Wait()
	return details
}

// buildVersionObjs 把候选与详情合成接口返回的版本对象。
func buildVersionObjs(top []versionCand, details map[string]*AlbumDetail, localTitles []string, trackCount int, artist string) []map[string]any {
	var out []map[string]any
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
		missing, extra := titleDiff(localTitles, songs)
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
		out = append(out, map[string]any{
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
	return out
}

// titleDiff 对比本地标题与远端曲目：missing 是远端有本地没有，extra 反之。
// 中文曲名经常带「(Live)」「- 现场版」这类后缀，除完全相等外还按 3 字以上
// 子串互相认定同一首，否则整张专辑都会算成「对不上」。
func titleDiff(localTitles, songs []string) (missing, extra []string) {
	if len(songs) == 0 || len(localTitles) == 0 {
		return nil, nil
	}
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
	return missing, extra
}

func sortVersionsByScore(out []map[string]any) []map[string]any {
	sort.SliceStable(out, func(i, j int) bool { return core.NumOr(out[i]["score"], 0) > core.NumOr(out[j]["score"], 0) })
	return out
}

// appendFallbackVersions 在没有命中或命中率过低时，追加「按曲目相似」的候选。
// 版本列表按专辑名检索，遇到平台把专辑名写成与本地标签完全不同（如只有
// 副标题）时会全军覆没，此时靠曲目匹配还能救回来。
func appendFallbackVersions(out []map[string]any, cfg *provider.Runtime, artist, hint string, localTitles []string, trackCount int, platforms []string) []map[string]any {
	bestRate := 0.0
	for _, v := range out {
		if r := core.NumOr(v["title_rate"], 0); r > bestRate {
			bestRate = r
		}
	}
	if len(out) > 0 && bestRate >= 0.5 {
		return out
	}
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
	return sortVersionsByScore(out)
}

// pruneVersions 按本地曲目数过滤明显不匹配的版本，只留第一个（最佳）无条件保留。
func pruneVersions(out []map[string]any, trackCount int) []map[string]any {
	if trackCount == 0 || len(out) == 0 {
		return out
	}
	lo := int(0.15 * float64(trackCount))
	if lo < 1 {
		lo = 1
	}
	hi := 3*trackCount + 2
	keep := []map[string]any{out[0]}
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
	return keep
}
