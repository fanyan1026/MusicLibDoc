package albummeta

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/naming"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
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

func limitStrings(list []string, n int) []string {
	if len(list) > n {
		return list[:n]
	}
	return list
}

func SongsMetaAny(list []SongMeta) []interface{} {
	out := make([]interface{}, 0, len(list))
	for _, s := range list {
		out = append(out, map[string]any{"id": s.ID, "name": s.Name, "duration": s.Duration})
	}
	return out
}

// mergeSameVersion 等价 albummeta._merge_same_version：同名 + 同曲目数视为同一个版本。
func mergeSameVersion(items []map[string]any) []map[string]any {
	var merged []map[string]any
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
			cp := map[string]any{}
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
func TrackMatchCandidates(cfg *provider.Runtime, artist string, localTitles []string, trackCount, limit, maxDetail int, platforms []string) []map[string]any {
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
	// 按注册表能力抓候选：有「歌手专辑」能力的先整批取，再做一次检索；
	// 哪个平台来抓、抓几次都不在这里写死，新增平台注册即参与。
	for _, src := range albumSources(platforms) {
		if src.ArtistAlbums != nil {
			cands = append(cands, artistAlbumsCached(cfg, src, artist, 0)...)
		}
		if src.AlbumSearch != nil {
			cands = append(cands, albumSearchCached(cfg, src, artist, "", limit)...)
		}
	}
	var out []map[string]any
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
		out = append(out, map[string]any{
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
func resolvePy(cfg *provider.Runtime, artist, albumHint string, trackCount int, localTitles []string) *model.Album {
	hint := naming.CleanAlbumName(albumHint)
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
	// second 只参与 review 内部置信度判断，两个分支的结论都是 review，
	// 所以这里不单独保留该变量。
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
		alts = append(alts, map[string]any{"name": core.Str(v["name"]), "source": core.Str(v["source"]),
			"year": core.NumOr(v["year"], 0), "tracks_total": core.NumOr(v["tracks_total"], 0),
			"id": core.Str(v["id"]), "score": core.NumOr(v["score"], 0),
			"title_hits": core.NumOr(v["title_hits"], 0), "title_rate": core.NumOr(v["title_rate"], 0)})
	}
	webArtist := core.Str(best["artist"])
	if webArtist == "" {
		webArtist = artist
	}
	return &model.Album{
		Name: core.Str(best["name"]), Artist: webArtist, Year: int(core.NumOr(best["year"], 0)),
		Source: core.Str(best["source"]), PlatformID: core.Str(best["id"]),
		UpdatedAt: time.Now().Unix(),
		Extra: map[string]any{
			"tracks_total": core.NumOr(best["tracks_total"], 0),
			"songs":        best["songs"], "songs_meta": best["songs_meta"],
			"score": core.NumOr(best["score"], 0), "name_score": core.NumOr(best["name_score"], 0),
			"title_hits": core.NumOr(best["title_hits"], 0), "title_rate": core.NumOr(best["title_rate"], 0),
			"version_count": len(versions), "match_by": core.OrDefault(core.Str(best["match_by"]), "name"),
			"state": state, "auto": state == "auto" || state == "auto_version",
			"ambiguous": state != "auto", "version_diff": diff,
			"alternatives": alts, "hint": hint, "track_count": trackCount,
		},
	}
}

// ---------- 槽位映射 / 版本贴合 ----------

// songKeyOf 用 verify._song_key 口径（先去掉括注再归一），与老版判重一致。

// ---------- 库 ----------

// AlbumNameInput 是手动匹配专辑名称时提交的字段。
// 平台 ID 的优先级（album_meta_id 优先于 id）由 HTTP 传输层解析，
// 这里只接收已经归一好的匹配参数。
type AlbumNameInput struct {
	Name        string
	Artist      string
	Source      string
	PlatformID  string
	Year        float64
	TracksTotal float64
	Score       *float64
	TitleRate   float64
	Songs       []any
	SongsMeta   []any
}

// BuildAlbumNameMeta 组装专辑匹配结果：曲目列表缺失时按平台 ID 回查详情。
func BuildAlbumNameMeta(in AlbumNameInput) model.Album {
	source := core.OrDefault(in.Source, "手动")
	pid := in.PlatformID
	songs := in.Songs
	songsMeta := in.SongsMeta
	tracksTotal := in.TracksTotal
	if pid != "" && len(songs) == 0 {
		if det := AlbumDetailFor(provider.NewRuntime(store.LoadConfigSnapshot()), source, pid); det != nil {
			songs = core.ToAnySlice(det.Songs)
			songsMeta = SongsMetaAny(det.SongsMeta)
			if tracksTotal == 0 {
				tracksTotal = float64(OrDefaultInt(det.Size, len(det.Songs)))
			}
		}
	}
	score := 100.0
	if in.Score != nil {
		score = *in.Score
	}
	return model.Album{
		Name: in.Name, Artist: in.Artist, Year: int(in.Year),
		Source: source, PlatformID: pid, Manual: true,
		Extra: map[string]any{
			"tracks_total": tracksTotal, "songs": songs, "songs_meta": songsMeta,
			"score": score, "title_rate": in.TitleRate, "version_diff": 0,
			"checked": time.Now().Unix(), "state": "auto",
		},
	}
}
