package albummeta

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// CandidatesPayload 执行单曲多源检索并返回候选列表。cfg 需由 jobConfig(j)
// 注入任务 ctx，使在途网络请求可取消；diag 仅用于本次检索的错误汇总。
func CandidatesPayload(cfg Obj, req Obj) (Obj, error) {
	id := core.Str(req["track_id"])
	rec := TrackByID(id)
	if rec == nil {
		return nil, fmt.Errorf("曲目不存在")
	}
	probe := Obj{}
	for k, v := range rec {
		probe[k] = v
	}
	for _, k := range []string{"title", "artist", "album"} {
		if v := core.Str(req[k]); v != "" {
			probe[k] = v
		}
	}
	diag := &provider.SearchDiag{}
	cfg["_diag"] = diag
	// 每个来源最多检索 20 条，全部拉正文，过滤掉没有歌词正文的条目。
	const candidateLimit = 20
	cands := provider.SearchAll(probe, cfg, candidateLimit)
	enriched := core.EnrichCandidates(probe, cands, cfg, len(cands))
	errors := provider.DiagList(cfg)
	delete(cfg, "_diag")
	out := make([]interface{}, 0, len(enriched))
	for _, e := range enriched {
		if strings.TrimSpace(e.Text) == "" {
			continue
		}
		preview := e.Text
		if lines := strings.Split(preview, "\n"); len(lines) > 40 {
			preview = strings.Join(lines[:40], "\n")
		}
		out = append(out, Obj{
			"source": e.Cand.Source, "id": e.Cand.ID, "title": e.Cand.Title,
			"artist": e.Cand.Artist, "album": e.Cand.Album, "duration": e.Cand.Duration,
			"metadata_score": e.Cand.Score, "final_score": e.FinalScore,
			"quality": Obj{"score": e.Quality.Score, "sync": e.Quality.Sync,
				"lines": e.Quality.Lines, "coverage": e.Quality.Coverage,
				"last": e.Quality.Last, "duration": e.Quality.Duration,
				"tail_gap": e.Quality.TailGap, "avg_gap": e.Quality.AvgGap,
				"ads": e.Quality.Ads, "bilingual": e.Quality.Bilingual,
				"reasons": core.ToAnySlice(e.Quality.Reasons)},
			"reasons": core.ToAnySlice(e.Reasons), "recommended": e.Recommended, "preview": preview,
			"text": e.Text,
		})
	}
	return Obj{"candidates": out, "errors": errors}, nil
}

// AlbumMetaKey 等价 albummeta._key：去噪音 + 中文数字转阿拉伯 + 只留 0-9a-z 与汉字。
// 必须先做繁简转换——本地可能是繁体（恒星的恆心/时光機/雌雄同體），平台是简体，不转换就匹配不上。
func AlbumMetaKey(s string) string {
	base := scan.NumeralToDigits(scan.CleanAlbumName(core.ToSimplified(s)))
	if base == "" {
		base = scan.NumeralToDigits(core.ToSimplified(s))
	}
	var b strings.Builder
	for _, r := range strings.ToLower(base) {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 0x4e00 && r <= 0x9fa5) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func runeLen(s string) int { return len([]rune(s)) }

func atoi4(s string) int {
	if len(s) < 4 {
		return 0
	}
	n, err := strconv.Atoi(s[:4])
	if err != nil {
		return 0
	}
	return n
}

func AlbumDetailFor(cfg Obj, source, albumID string) *AlbumDetail {
	albumID = strings.TrimSpace(albumID)
	if albumID == "" {
		return nil
	}
	if strings.Contains(strings.ToLower(source), "qq") {
		return qqAlbumDetail(cfg, albumID)
	}
	return AlbumDetailNetease(cfg, albumID)
}

// LoadAlbumMeta 返回库里的专辑规范名；兼容旧库 db["albums"] 与 Go 早期 db["album_meta"]。
func LoadAlbumMeta() Obj {
	var m Obj
	store.DbRead(func(db Obj) {
		if x, ok := db["albums"].(Obj); ok {
			cp := make(Obj, len(x))
			for k, v := range x {
				cp[k] = v
			}
			m = cp
			return
		}
		if old, ok := db["album_meta"].(Obj); ok {
			cp := make(Obj, len(old))
			for k, v := range old {
				cp[k] = v
			}
			m = cp
		}
	})
	if m == nil {
		m = Obj{}
	}
	return m
}

func SaveAlbumMeta(albumID string, meta Obj) error {
	meta["ts"] = time.Now().Unix()
	err := store.DbWrite(func(db Obj) {
		m, _ := db["albums"].(Obj)
		if m == nil {
			m = Obj{}
			db["albums"] = m
		}
		m[albumID] = core.CopyObj(meta)
	})
	scan.LibraryCache.Reset()
	return err
}

// AlbumVersionsForAPI /api/album/versions 同步返回（与 Python app.py 字段一致）。
func AlbumVersionsForAPI(cfg Obj, albumID, albumNameQ, artistQ, platforms string) Obj {
	var tracks []Obj
	for _, t := range TrackList() {
		if core.Str(t["album_id"]) == albumID {
			tracks = append(tracks, t)
		}
	}
	if len(tracks) == 0 {
		// 不能返回 nil：JSON 会变成 null，前端读 versions.length 会直接报
		// “Cannot read properties of null (reading 'length')”。给空数组和明确原因。
		return Obj{"album_id": albumID, "error": "这张专辑已不在曲库里，请先重新扫描音乐库",
			"versions": []interface{}{}, "artist_albums": []interface{}{},
			"local_count": 0, "local_titles": []interface{}{}, "current": Obj{},
			"hint": albumNameQ, "query": albumNameQ, "artist": artistQ}
	}
	first := tracks[0]
	current := LoadAlbumMeta()[albumID]
	cur := Obj{}
	if m, ok := current.(Obj); ok {
		cur = m
	}
	who := artistQ
	if who == "" {
		who = core.Str(first["album_artist"])
		if who == "" {
			who = core.Str(first["artist"])
		}
	}
	hint := albumNameQ
	if hint == "" {
		hint = core.Str(first["album_name"])
	}
	var localTitles []string
	for _, t := range tracks {
		ti := core.Str(t["title"])
		if ti == "" {
			ti = core.Str(t["name"])
		}
		localTitles = append(localTitles, ti)
	}
	var plats []string
	if platforms != "" && platforms != "all" {
		for _, p := range strings.Split(platforms, ",") {
			switch strings.TrimSpace(p) {
			case "netease", "网易云":
				plats = append(plats, "网易云")
			case "qq", "QQ音乐":
				plats = append(plats, "QQ音乐")
			}
		}
	}
	versions := albumVersionsPy(cfg, who, hint, localTitles, len(tracks), 8, 16, plats)
	var versionsAny = []interface{}{}
	for _, v := range versions {
		versionsAny = append(versionsAny, v)
	}
	var artistAlbums = []interface{}{}
	for _, a := range albumSearchArtist(cfg, who, 12) {
		if a.Artist != "" && core.PSim(who, a.Artist) < 0.5 {
			continue
		}
		artistAlbums = append(artistAlbums, Obj{"source": a.Source, "id": a.ID, "name": a.Name,
			"artist": a.Artist, "size": a.Size, "year": a.Year})
	}
	// 限定 QQ 时，再补一批 QQ 歌手专辑里与检索词相近的（与 1.8.38 app.py 一致）
	if contains(plats, "QQ音乐") {
		extra := []interface{}{}
		for _, a := range qqArtistAlbums(cfg, who, 0) {
			if hint != "" && core.PSim(hint, a.Name) >= 0.55 {
				extra = append(extra, Obj{"source": a.Source, "id": a.ID, "name": a.Name,
					"artist": a.Artist, "size": a.Size, "year": a.Year})
			}
		}
		if len(extra) > 8 {
			extra = extra[:8]
		}
		artistAlbums = append(artistAlbums, extra...)
	}
	return Obj{
		"album_id": albumID, "hint": core.Str(first["album_name"]), "query": hint, "artist": who,
		"local_count": len(tracks), "local_titles": core.ToAnySlice(localTitles),
		"current": cur, "versions": versionsAny, "artist_albums": artistAlbums,
	}
}

// ResolveAlbums 批量规范化（同步版本，供全自动任务内部复用）。
func ResolveAlbums(cfg Obj, albumIDs []string, force bool) (Obj, Obj) {
	return ResolveAlbumsEx(cfg, albumIDs, force, nil, nil, nil)
}

func MergeResolvedAlbumChanges(cur, changed, items Obj) {
	for k, v := range changed {
		if existing, _ := cur[k].(Obj); existing != nil {
			manual, _ := existing["manual"].(bool)
			if manual && core.Str(existing["name"]) != "" {
				items[k] = core.Str(existing["name"])
				continue
			}
		}
		if m, ok := v.(Obj); ok {
			cur[k] = core.CopyObj(m)
		} else {
			cur[k] = v
		}
	}
}

// ResolveAlbumsEx 在批量规范化基础上支持进度回调与取消检查。
// onProgress(done, total) 在每张专辑处理前调用；cancelled 返回 true 时提前中止，
// 已解析成功的专辑仍会落盘，避免丢失中途结果。
func ResolveAlbumsEx(cfg Obj, albumIDs []string, force bool,
	onProgress func(done, total int), cancelled func() bool,
	onMatched func(albumID string, meta Obj)) (Obj, Obj) {
	metas := LoadAlbumMeta()
	// 只记录本次真正解析成功的专辑，写回时按键合并，避免用锁外读到的
	// 整表快照覆盖掉并发的手工保存结果。
	changed := Obj{}
	items := Obj{}
	failed := Obj{}
	local := map[string][]Obj{}
	var order []string
	for _, t := range TrackList() {
		aid := core.Str(t["album_id"])
		if len(albumIDs) > 0 && !contains(albumIDs, aid) {
			continue
		}
		if _, ok := local[aid]; !ok {
			order = append(order, aid)
		}
		local[aid] = append(local[aid], t)
	}
	total := len(order)
	for i, aid := range order {
		if cancelled != nil && cancelled() {
			break
		}
		if onProgress != nil {
			onProgress(i, total)
		}
		ts := local[aid]
		existing, _ := metas[aid].(Obj)
		_, hasState := existing["state"]
		_, hasSongs := existing["songs"]
		manual, _ := existing["manual"].(bool)
		if existing != nil && core.Str(existing["name"]) != "" && (manual || (!force && (hasState || hasSongs))) {
			items[aid] = core.Str(existing["name"])
			continue
		}
		first := ts[0]
		artist := core.Str(first["album_artist"])
		if artist == "" {
			artist = core.Str(first["artist"])
		}
		hint := core.Str(first["album_name"])
		var titles []string
		for _, t := range ts {
			ti := core.Str(t["title"])
			if ti == "" {
				ti = core.Str(t["name"])
			}
			titles = append(titles, ti)
		}
		meta := resolvePy(cfg, artist, hint, len(ts), titles)
		if meta == nil {
			failed[aid] = fmt.Sprintf("平台未找到匹配专辑（线索「%s / %s」）", artist, scan.CleanAlbumName(hint))
			continue
		}
		metas[aid] = meta
		changed[aid] = meta
		items[aid] = core.Str(meta["name"])
		// 先通知调用方（任务快照），让前端在长匹配过程中看到列表逐条变化；
		// 落盘仍沿用末尾批量合并，避免每张专辑都重写整库。
		if onMatched != nil {
			onMatched(aid, meta)
		}
	}
	// 只合并本次解析成功的 albumID：锁外读到的整表快照可能已经过期，
	// 直接整表写回会吞掉并发的手工保存 / 自动匹配结果。
	if err := store.DbWrite(func(db Obj) {
		cur, _ := db["albums"].(Obj)
		if cur == nil {
			if legacy, ok := db["album_meta"].(Obj); ok && legacy != nil {
				cur = legacy
			} else {
				cur = Obj{}
			}
		}
		MergeResolvedAlbumChanges(cur, changed, items)
		db["albums"] = cur
	}); err != nil {
		for aid := range changed {
			delete(items, aid)
			failed[aid] = "保存失败：" + err.Error()
		}
	}
	scan.LibraryCache.Reset()
	return items, failed
}
