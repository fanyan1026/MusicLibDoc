package scan

// 曲库结构构建：专辑合并、歌手/专辑树与统计、可见问题列表。
import (
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func visibleIssues(t map[string]any) []map[string]any {
	renameOn := renameAudioOn()
	var out []map[string]any
	for _, i := range issueListRaw(t) {
		extra := issueExtraRaw(i)
		if b, _ := extra["hidden"].(bool); b {
			continue
		}
		if b, _ := extra["rename_only"].(bool); b && !renameOn {
			continue
		}
		if core.Str(i["label"]) == "" {
			// 复制一份再补 label：库里这条 issue 可能正被别的请求读，原地改会撞 map 并发
			cp := core.CopyObj(i)
			cp["label"] = issueLabels[core.Str(i["code"])]
			out = append(out, cp)
			continue
		}
		out = append(out, i)
	}
	return out
}
func albumStats(tracks []map[string]any) map[string]any {
	stat := map[string]any{"tracks": len(tracks), "ok": 0, "bad": 0, "warn": 0, "missing": 0, "no_timeline": 0,
		"encoding": 0, "timeline": 0, "filename": 0, "tag": 0, "issues": 0, "instrumental": 0,
		"verified": 0, "verify_bad": 0, "info": 0}
	inc := func(k string) {
		v, _ := stat[k].(int)
		stat[k] = v + 1
	}
	for _, t := range tracks {
		switch core.Str(t["status"]) {
		case "ok":
			inc("ok")
		case "bad":
			inc("bad")
		case "warn":
			inc("warn")
		}
		if b, _ := t["instrumental"].(bool); b {
			inc("instrumental")
		}
		if v, ok := t["verify"].(map[string]any); ok && core.Str(v["status"]) != "" {
			inc("verified")
			st := core.Str(v["status"])
			if st == "wrong" || st == "warn" {
				inc("verify_bad")
			}
		}
		vis := visibleIssues(t)
		for range vis {
			inc("issues")
		}
		hasInfo := false
		for _, i := range vis {
			if core.Str(i["level"]) == "info" {
				hasInfo = true
			}
			switch core.Str(i["code"]) {
			case "lyric_missing":
				inc("missing")
			case "no_timeline":
				inc("no_timeline")
			case "encoding_bad":
				inc("encoding")
			case "timeline_invalid":
				inc("timeline")
			case "filename_mismatch":
				inc("filename")
			case "tag_mismatch":
				inc("tag")
			}
		}
		if hasInfo {
			inc("info")
		}
	}
	return stat
}

type albumIdentityKey struct {
	dir        string
	source     string
	platformID string
}

// coalesceAlbumIDs 把「同一目录 + 同一个平台专辑 ID」的多个 album_id 归到一张卡。
//
// 自动匹配把曲目拆成两张卡的典型场景：同一路径下，部分曲目有 album 标签、
// 部分没有，扫描时 album_id 按「艺人 + 专辑显示名」算就分成两组；但用户已经
// 给两组选了同一个平台版本（meta.id 相同）。此时按标签再分组没有意义，
// 直接在这里合并视图，不改音频文件、不改 album_id 的扫描口径。
func coalesceAlbumIDs(albumOrder []string, byAlbum map[string][]map[string]any, albumMeta map[string]any) ([]string, map[string][]map[string]any, map[string][]string) {
	groups := map[albumIdentityKey][]string{}
	var order []albumIdentityKey
	for _, id := range albumOrder {
		ts := byAlbum[id]
		if len(ts) == 0 {
			continue
		}
		m, _ := albumMeta[id].(map[string]any)
		pid := strings.TrimSpace(core.Str(m["id"]))
		if pid == "" {
			continue
		}
		dir := strings.TrimSpace(core.Str(ts[0]["album_dir"]))
		if dir == "" {
			dir = filepath.Dir(core.Str(ts[0]["path"]))
		}
		if dir == "" {
			continue
		}
		// CD1/CD2 这类分盘目录是同一张实体专辑：匹配到同一个平台 ID 时
		// 应合成一张卡。把分盘目录归一到父目录，让同专辑的不同分盘落到同一 key；
		// 普通目录（两份拷贝）保持原样，不会被误合并。
		keyDir := dir
		if base := filepath.Base(dir); base != "" && LooksLikeAlbumFolder(base) {
			if _, disc := splitDisc(base); disc > 0 {
				keyDir = filepath.Dir(dir)
			}
		}
		k := albumIdentityKey{dir: keyDir, source: core.Str(m["source"]), platformID: pid}
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], id)
	}
	alias := map[string]string{}
	merged := map[string][]string{}
	for _, k := range order {
		ids := groups[k]
		if len(ids) < 2 {
			continue
		}
		canonical := ids[0]
		for _, id := range ids[1:] {
			if len(byAlbum[id]) > len(byAlbum[canonical]) ||
				(len(byAlbum[id]) == len(byAlbum[canonical]) && id < canonical) {
				canonical = id
			}
		}
		for _, id := range ids {
			if id == canonical {
				continue
			}
			alias[id] = canonical
			merged[canonical] = append(merged[canonical], id)
		}
	}
	if len(alias) == 0 {
		return albumOrder, byAlbum, nil
	}
	nextOrder := make([]string, 0, len(albumOrder))
	nextBy := make(map[string][]map[string]any, len(byAlbum))
	for _, id := range albumOrder {
		target := alias[id]
		if target == "" {
			target = id
		}
		if _, seen := nextBy[target]; !seen {
			nextOrder = append(nextOrder, target)
		}
		nextBy[target] = append(nextBy[target], byAlbum[id]...)
	}
	return nextOrder, nextBy, merged
}

// libraryBuild 是曲库视图构建的状态：先按 album_id 分组，再依次生成
// 专辑卡、曲目行、歌手节点。状态集中的好处是各步骤之间只靠字段传递，
// 不必把十几个局部变量沿函数体往下带。
type libraryBuild struct {
	tracks    []map[string]any
	orphans   []string
	albumMeta map[string]any
	aliases   map[string]string
	coverRefs *legacyCoverRefBatch
	skeleton  bool // 只构建 /api/library 列表页骨架，不为十万首曲目生成 trackView
	compact   bool // 骨架去掉 track_ids/merged_ids 与艺人 albums/album_ids 副本

	artistsMap map[string]any
	albumsMap  map[string]any
	byAlbum    map[string][]map[string]any
	albumOrder []string
	mergedIDs  map[string][]string
}

type libraryBuildOptions struct {
	skeleton bool
	compact  bool
}

func buildLibrary(tracks []map[string]any, orphans []string, albumMeta map[string]any) map[string]any {
	return buildLibraryWithOptions(tracks, orphans, albumMeta, libraryBuildOptions{})
}

// buildSkeletonLibrary 直接构建列表页骨架：完整视图的专辑/歌手字段与统计口径
// 不变，但跳过每首曲目的 trackView（尤其是 viewTitle 的磁盘兜底与 issue 列表），
// compact 时也不生成前端列表页不用的 id 副本。十万级库首屏无需构建完整逐曲视图。
func buildSkeletonLibrary(tracks []map[string]any, orphans []string, albumMeta map[string]any, compact bool) map[string]any {
	return buildLibraryWithOptions(tracks, orphans, albumMeta, libraryBuildOptions{skeleton: true, compact: compact})
}

func buildLibraryWithOptions(tracks []map[string]any, orphans []string, albumMeta map[string]any, opts libraryBuildOptions) map[string]any {
	lb := &libraryBuild{
		tracks:     tracks,
		orphans:    orphans,
		albumMeta:  albumMeta,
		aliases:    loadArtistAliasMap(),
		coverRefs:  newLegacyCoverRefBatch(),
		skeleton:   opts.skeleton,
		compact:    opts.compact,
		artistsMap: map[string]any{},
		albumsMap:  map[string]any{},
		byAlbum:    map[string][]map[string]any{},
	}
	defer lb.coverRefs.release()
	if lb.albumMeta == nil {
		lb.albumMeta = map[string]any{}
	}
	lb.groupAlbums()
	lb.albumOrder, lb.byAlbum, lb.mergedIDs = coalesceAlbumIDs(lb.albumOrder, lb.byAlbum, lb.albumMeta)
	for _, albumID := range lb.albumOrder {
		lb.createAlbumCard(albumID)
	}
	albums := make([]map[string]any, 0, len(lb.albumOrder))
	for _, albumID := range lb.albumOrder {
		albums = append(albums, lb.fillAlbumView(albumID))
	}
	artists := lb.buildArtists(albums)
	sort.Slice(albums, func(i, j int) bool {
		if core.Str(albums[i]["artist"]) != core.Str(albums[j]["artist"]) {
			return core.Str(albums[i]["artist"]) < core.Str(albums[j]["artist"])
		}
		return core.Str(albums[i]["name"]) < core.Str(albums[j]["name"])
	})
	orphView := orphanViews(orphans)
	// 整份视图共享一次曲库版本递增，AlbumCoverLocator/Hash 也不会再按专辑
	// 数量反复失效重建；pin 由上面的 defer 在写库结束后统一释放。
	lb.coverRefs.flush()
	return map[string]any{"artists": artists, "albums": albums, "orphans": orphView, "orphan_count": len(orphans)}
}

// groupAlbums 按 album_id 聚合曲目，并记住首次出现的顺序。
func (lb *libraryBuild) groupAlbums() {
	for _, t := range lb.tracks {
		aid := core.Str(t["album_id"])
		if aid == "" {
			continue
		}
		if _, ok := lb.byAlbum[aid]; !ok {
			lb.albumOrder = append(lb.albumOrder, aid)
		}
		lb.byAlbum[aid] = append(lb.byAlbum[aid], t)
	}
}

// metaOf 取专辑的平台元数据，没有就是空对象。
func (lb *libraryBuild) metaOf(albumID string) map[string]any {
	if m, ok := lb.albumMeta[albumID].(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

// createAlbumCard 建专辑卡骨架并挂到对应歌手节点上。
func (lb *libraryBuild) createAlbumCard(albumID string) {
	ts := lb.byAlbum[albumID]
	first := ts[0]
	name, kind := lb.artistNameFor(albumID)
	artistID := shortHash(ArtistNormKey(name))
	if _, ok := lb.artistsMap[artistID]; !ok {
		lb.artistsMap[artistID] = map[string]any{"id": artistID, "name": name, "albums": []interface{}{}, "cover": ""}
	}
	meta := lb.metaOf(albumID)
	dir := core.Str(first["album_dir"])
	artistName := name
	if core.Str(meta["artist"]) != "" {
		artistName = core.Str(meta["artist"])
	}
	single := isSingleAlbum(first, len(ts))
	alb := map[string]any{
		"id": albumID, "artist": artistName, "artist_id": artistID,
		"artist_kind": kind, "dir": dir,
		"single": single,
	}
	lb.albumsMap[albumID] = alb
	a := lb.artistsMap[artistID].(map[string]any)
	a["albums"] = append(a["albums"].([]interface{}), albumID)
}

// artistNameFor 定这张专辑的歌手名与歌手类型。
func (lb *libraryBuild) artistNameFor(albumID string) (string, string) {
	ts := lb.byAlbum[albumID]
	first := ts[0]
	aa := albumArtistOfRaw(ts, lb.aliases)
	// 正常标签直接用；只有标签被写成专辑目录名（如「2006 - Forever 新歌+精选
	// 2CD」「2019 - The Fame Monster」）才需要纠正，否则专辑目录会越级成顶级
	// 歌手节点，真实艺人（元数据里的 S.H.E）反而只出现在详情里。
	existing := strings.TrimSpace(core.Str(first["album_artist"]))
	name := ""
	badTag := existing != "" && looksLikeAlbumAsArtist(existing, core.Str(first["album_dir"]))
	if existing != "" && !badTag {
		name = canonicalArtistName(parseArtist(existing).Main, lb.aliases)
	}
	if name == "" && badTag {
		// 已刮削的专辑优先用平台真实艺人；未匹配的从目录层级往上找歌手目录。
		if real := strings.TrimSpace(core.Str(lb.metaOf(albumID)["artist"])); real != "" {
			name = canonicalArtistName(parseArtist(real).Main, lb.aliases)
		}
		if name == "" {
			if fromDir := inferArtistFromAlbumDir(core.Str(first["album_dir"])); fromDir != "" {
				name = canonicalArtistName(parseArtist(fromDir).Main, lb.aliases)
			}
		}
	}
	if name == "" {
		name = aa.Main
	}
	kind := core.Str(first["album_artist_kind"])
	if kind == "" {
		kind = aa.Kind
	}
	return name, kind
}

// fillAlbumView 补齐专辑卡的名称、匹配状态、统计与曲目行。
func (lb *libraryBuild) fillAlbumView(albumID string) map[string]any {
	ts := lb.byAlbum[albumID]
	meta := lb.metaOf(albumID)
	a := lb.albumsMap[albumID].(map[string]any)
	dirName := albumDirName(ts)
	applied := albumApplied(meta)
	name, suggest := dirName, ""
	if applied && core.Str(meta["name"]) != "" {
		name = core.Str(meta["name"])
	} else if core.Str(meta["name"]) != "" {
		suggest = core.Str(meta["name"])
	}
	a["name"] = name
	a["suggest"] = suggest
	a["state"] = albumState(meta, applied)
	fillAlbumMetaFields(a, meta, dirName, lb.mergedIDs[albumID])
	if lb.compact {
		delete(a, "merged_ids")
	}
	tr := sortAlbumTracks(ts)
	a["discs"] = discCount(tr)
	if !lb.skeleton {
		views := make([]interface{}, 0, len(tr))
		for _, x := range tr {
			views = append(views, lb.trackView(a, x))
		}
		a["tracks"] = views
	}
	a["stats"] = albumStats(tr)
	single, _ := a["single"].(bool)
	a["cover"] = coverURL(albumID, core.Str(a["dir"]), !single, tr, lb.coverRefs)
	if !lb.compact {
		a["track_ids"] = trackIDs(tr)
	}
	a["path"] = a["dir"]
	return a
}

// albumDirName 是专辑目录兜底名。
func albumDirName(ts []map[string]any) string {
	first := ts[0]
	dirName := core.Str(first["album_name"])
	if dirName == "" {
		dirName = core.Str(first["album"])
	}
	if dirName == "" {
		dirName = "未知专辑"
	}
	return dirName
}

// albumApplied 判断这张卡是否真的匹配到了平台。
func albumApplied(meta map[string]any) bool {
	if b, _ := meta["manual"].(bool); b {
		return true
	}
	if st := core.Str(meta["state"]); st == "auto" || st == "auto_version" {
		return true
	}
	if core.Str(meta["name"]) != "" && meta["state"] == nil {
		// 只有名字没有平台映射不是「已匹配」：标签编辑拆分专辑时会把
		// 少数派卡的平台字段清掉、只留 name/artist，若仅凭 name 判定
		// applied，那张卡会显示「已自动匹配」却没有封面和 platform_id。
		// 必须同时有 id 或 source 才算真正匹配到平台。
		if b, _ := meta["ambiguous"].(bool); !b &&
			(core.Str(meta["id"]) != "" || core.Str(meta["source"]) != "") {
			return true
		}
	}
	return false
}

// albumState 决定卡片的匹配状态文案。
func albumState(meta map[string]any, applied bool) string {
	state := core.Str(meta["state"])
	if state != "" {
		return state
	}
	if core.Str(meta["name"]) != "" && applied {
		return "auto"
	}
	if len(meta) == 0 {
		return "none"
	}
	return "review"
}

// fillAlbumMetaFields 把平台元数据摊到卡片上（数值一律 0 兜底）。
func fillAlbumMetaFields(a, meta map[string]any, dirName string, merged []string) {
	a["version_diff"] = core.NumOr(meta["version_diff"], 0)
	// 文件夹名只用于说明专辑来自哪个目录，不能带「未分类专辑（…）」这类
	// 扫描兜底标记——否则匹配成功后详情页仍显示「未分类专辑」，像没匹配上。
	a["dir_name"] = stripAlbumFallbackMarker(dirName)
	a["name_source"] = core.Str(meta["source"])
	a["platform_id"] = core.Str(meta["id"])
	a["merged_ids"] = core.ToAnySlice(merged)
	a["manual"] = meta["manual"] == true
	a["tag_locked"] = meta["tag_locked"] == true
	a["ambiguous"] = meta["ambiguous"] == true
	a["title_rate"] = core.NumOr(meta["title_rate"], 0)
	a["title_hits"] = core.NumOr(meta["title_hits"], 0)
	a["version_count"] = core.NumOr(meta["version_count"], 0)
	a["year"] = core.NumOr(meta["year"], 0)
	a["tracks_total"] = core.NumOr(meta["tracks_total"], 0)
	songs := 0
	if s, ok := meta["songs"].([]interface{}); ok {
		songs = len(s)
	}
	a["songs_total"] = songs
	a["meta_score"] = core.NumOr(meta["score"], 0)
	a["cover"] = ""
}

// sortAlbumTracks 按碟号、曲号、文件名稳定排序，且不改动原切片。
func sortAlbumTracks(ts []map[string]any) []map[string]any {
	tr := append([]map[string]any{}, ts...)
	sort.SliceStable(tr, func(i, j int) bool {
		di, dj := core.NumOr(tr[i]["disc"], 0), core.NumOr(tr[j]["disc"], 0)
		if di != dj {
			return di < dj
		}
		ti, tj := core.Str(tr[i]["track_no"]), core.Str(tr[j]["track_no"])
		if ti != tj {
			// 曲号字符串在 1000 以上是 4 位、999 以下是 3 位，直接按字典序会把
			// "1000" 排在 "999" 前；能解析成整数时按数值比较。
			ni, erri := strconv.Atoi(strings.TrimSpace(ti))
			nj, errj := strconv.Atoi(strings.TrimSpace(tj))
			if erri == nil && errj == nil && ni != nj {
				return ni < nj
			}
			return ti < tj
		}
		return core.Str(tr[i]["name"]) < core.Str(tr[j]["name"])
	})
	return tr
}

// discCount 统计专辑里有几种碟号（碟号为空的曲目不计）。
func discCount(tr []map[string]any) int {
	discs := map[float64]bool{}
	for _, x := range tr {
		if d := core.NumOr(x["disc"], 0); d != 0 {
			discs[d] = true
		}
	}
	return len(discs)
}

func trackIDs(tr []map[string]any) []interface{} {
	ids := make([]interface{}, 0, len(tr))
	for _, x := range tr {
		ids = append(ids, core.Str(x["id"]))
	}
	return ids
}

// buildArtists 汇总每张专辑到它的歌手节点，并按名字排序、算歌手统计。
func (lb *libraryBuild) buildArtists(albums []map[string]any) []map[string]any {
	// 先按 artist_id 分桶，避免「每个歌手遍历全部专辑」的 O(专辑 × 歌手) 扫描。
	byArtist := make(map[string][]map[string]any, len(lb.artistsMap))
	for _, al := range albums {
		aid := core.Str(al["artist_id"])
		byArtist[aid] = append(byArtist[aid], al)
	}
	var artists []map[string]any
	for _, v := range lb.artistsMap {
		a := v.(map[string]any)
		albs := byArtist[core.Str(a["id"])]
		a["album_count"] = len(albs)
		cover := ""
		for _, al := range albs {
			if core.Str(al["cover"]) != "" {
				cover = core.Str(al["cover"])
				break
			}
		}
		a["cover"] = cover
		if !lb.compact {
			a["albums"] = albs
			var ids []interface{}
			for _, al := range albs {
				ids = append(ids, core.Str(al["id"]))
			}
			a["album_ids"] = ids
		} else {
			// createAlbumCard 先用专辑 id 列表占位，这里 compact 必须删掉。
			delete(a, "albums")
			delete(a, "album_ids")
		}
		artists = append(artists, a)
	}
	sort.Slice(artists, func(i, j int) bool { return core.Str(artists[i]["name"]) < core.Str(artists[j]["name"]) })
	for _, a := range artists {
		albs, _ := byArtist[core.Str(a["id"])]
		a["stats"] = artistStats(albs)
	}
	return artists
}

// artistStats 汇总歌手下的专辑数、曲目数、缺歌词数与被抑制前的问题数。
func artistStats(albs []map[string]any) map[string]any {
	total, missing, issues := 0, 0, 0
	for _, al := range albs {
		st, _ := al["stats"].(map[string]any)
		total += int(core.NumOr(st["tracks"], 0))
		missing += int(core.NumOr(st["missing"], 0))
		issues += int(core.NumOr(st["issues"], 0))
	}
	return map[string]any{"albums": len(albs), "tracks": total, "missing": missing, "issues": issues}
}

// orphanViews 把孤儿歌词路径转成展示行，最多列 200 条。
func orphanViews(orphans []string) []interface{} {
	orph := orphans
	if len(orph) > 200 {
		orph = orph[:200]
	}
	view := make([]interface{}, 0, len(orph))
	for _, p := range orph {
		view = append(view, map[string]any{"path": p, "name": filepath.Base(p)})
	}
	return view
}
