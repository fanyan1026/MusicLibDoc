// Package albummeta 提供专辑元数据读写、平台专辑详情缓存与字段匹配。
package albummeta

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/media"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// albumObjMap 把 typed 专辑表转回 Obj 形态（对外 API / 合并逻辑仍以 Obj 交互）。
func albumObjMap(tbl map[string]model.Album) map[string]any {
	out := make(map[string]any, len(tbl))
	for k, a := range tbl {
		out[k] = a.Obj()
	}
	return out
}

// probeForCandidates 构造单曲检索用的搜索词。库里的 artist/album 可能是扫描时
// 标签为空、用多层目录名兜底留下的值（如「2006 - Forever 新歌+精选 2CD」），
// 直接拿它去搜会把 S.H.E 的《触电》搜成别人的歌。实时读一次文件标签纠正，
// 无需用户全库重扫；路径必须在配置的音乐目录内才采信，读失败则沿用库值。
// 请求里显式指定的搜索词优先级最高（用户手动改名重搜）。
// CandidateQuery 是歌词候选检索条件；Title/Artist/Album 为空时用曲目
// 实时标签或库记录补齐，Sources 为空表示全部启用来源。
type CandidateQuery struct {
	TrackID string
	Title   string
	Artist  string
	Album   string
	Sources string
}

func probeForCandidates(req CandidateQuery) map[string]any {
	rec := TrackByID(req.TrackID)
	probe := map[string]any{}
	for k, v := range rec {
		probe[k] = v
	}
	// path 来自曲库记录（扫描时写入），不是用户输入，天然可信；这里不再用
	// music_dirs 二次校验——NAS 上若目录来自授权环境变量或软链，SafeInside
	// 很容易误判，导致真实标签读不到、搜索词退回目录名。读失败则沿用库值。
	if p := core.Str(rec["path"]); p != "" && filepath.IsAbs(p) {
		if audio, err := media.ReadAudio(p); err == nil {
			if v := strings.TrimSpace(audio.Title); v != "" {
				probe["title"] = v
			}
			if v := strings.TrimSpace(audio.Artist); v != "" {
				probe["artist"] = v
			}
			if v := strings.TrimSpace(audio.Album); v != "" {
				probe["album"] = v
			}
		}
	}
	for _, f := range []struct{ key, val string }{
		{"title", req.Title}, {"artist", req.Artist}, {"album", req.Album},
	} {
		if f.val != "" {
			probe[f.key] = f.val
		}
	}
	return probe
}

// realTagsForTrack 从库记录的 path 实时读音频标签，覆盖被目录名兜底污染的
// title/artist/album（tag_* 原值也一并纠正）。path 来自曲库记录、可信；
// 读失败或标签为空则原样返回，不影响调用方。
func realTagsForTrack(rec map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range rec {
		out[k] = v
	}
	p := core.Str(rec["path"])
	if p == "" || !filepath.IsAbs(p) {
		return out
	}
	audio, err := media.ReadAudio(p)
	if err != nil {
		return out
	}
	if v := strings.TrimSpace(audio.Title); v != "" {
		out["title"] = v
		out["tag_title"] = v
	}
	if v := strings.TrimSpace(audio.Artist); v != "" {
		out["artist"] = v
		out["tag_artist"] = v
	}
	if v := strings.TrimSpace(audio.Album); v != "" {
		out["album"] = v
		out["tag_album"] = v
	}
	if v := strings.TrimSpace(audio.AlbumArtist); v != "" {
		out["album_artist"] = v
	}
	return out
}

// CandidatesPayload 执行单曲多源检索并返回候选列表。cfg 是带任务取消
// 上下文的 provider 运行时；诊断只挂在本轮派生的运行时上，请求之间隔离。
func CandidatesPayload(cfg *provider.Runtime, req CandidateQuery) (map[string]any, error) {
	id := req.TrackID
	rec := TrackByID(id)
	if rec == nil {
		return nil, fmt.Errorf("曲目不存在")
	}
	probe := probeForCandidates(req)
	rt := cfg.WithDiag()
	// 每个来源最多检索 20 条，全部拉正文，过滤掉没有歌词正文的条目。
	const candidateLimit = 20
	cands := provider.SearchAllOnly(probe, rt, candidateLimit, candidateSourceFilter(req))
	enriched := core.EnrichCandidates(probe, cands, len(cands), func(c *core.Candidate) string {
		return provider.EnsureLyric(rt, c)
	})
	errors, errorItems := rt.DiagSnapshotAndClear()
	out := make([]interface{}, 0, len(enriched))
	for _, e := range enriched {
		if strings.TrimSpace(e.Text) == "" {
			continue
		}
		preview := e.Text
		if lines := strings.Split(preview, "\n"); len(lines) > 40 {
			preview = strings.Join(lines[:40], "\n")
		}
		out = append(out, map[string]any{
			"source": e.Cand.Source, "id": e.Cand.ID, "title": e.Cand.Title,
			"artist": e.Cand.Artist, "album": e.Cand.Album, "duration": e.Cand.Duration,
			"metadata_score": e.Cand.Score, "final_score": e.FinalScore,
			"quality": map[string]any{"score": e.Quality.Score, "sync": e.Quality.Sync,
				"lines": e.Quality.Lines, "coverage": e.Quality.Coverage,
				"last": e.Quality.Last, "duration": e.Quality.Duration,
				"tail_gap": e.Quality.TailGap, "avg_gap": e.Quality.SecPerLine,
				"ads": e.Quality.Ads, "bilingual": e.Quality.Bilingual,
				"reasons": core.ToAnySlice(e.Quality.Reasons)},
			"reasons": core.ToAnySlice(e.Reasons), "recommended": e.Recommended, "preview": preview,
			"text": e.Text,
		})
	}
	return map[string]any{
		"candidates":  out,
		"errors":      errors,
		"error_items": errorItems,
		// 实际用于检索的歌名/歌手/专辑，回传给搜索框显示，避免框里仍旧是目录名。
		"query": map[string]any{
			"title":  core.Str(probe["title"]),
			"artist": core.Str(probe["artist"]),
			"album":  core.Str(probe["album"]),
		},
	}, nil
}

// candidateSourceFilter 解析前端勾选的平台代号（sources=netease,qq）。
// 空值返回 nil，表示按配置里启用的全部平台检索。
func candidateSourceFilter(req CandidateQuery) map[string]bool {
	raw := strings.TrimSpace(req.Sources)
	if raw == "" || raw == "all" {
		return nil
	}
	out := map[string]bool{}
	for _, k := range strings.Split(raw, ",") {
		if k = strings.TrimSpace(k); k != "" {
			out[k] = true
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// AlbumMetaKey 等价 albummeta._key：去噪音 + 中文数字转阿拉伯 + 只留字母与数字。
// 必须先做繁简转换——本地可能是繁体（恒星的恆心/时光機/雌雄同體），平台是简体，不转换就匹配不上。
// 过滤用 unicode.IsLetter 而不是「a-z + 汉字区间」：假名/谚文/西里尔专辑名会让
// key 恒为空，匹配全灭；且「同名最多 3 条」的去重按空键计数，第 4 张起被跳过。
func AlbumMetaKey(s string) string {
	base := scan.NumeralToDigits(scan.CleanAlbumName(core.ToSimplified(s)))
	if base == "" {
		base = scan.NumeralToDigits(core.ToSimplified(s))
	}
	var b strings.Builder
	for _, r := range strings.ToLower(base) {
		if unicode.IsLetter(r) || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func runeLen(s string) int { return len([]rune(s)) }

func AlbumDetailFor(cfg *provider.Runtime, source, albumID string) *AlbumDetail {
	albumID = strings.TrimSpace(albumID)
	if albumID == "" {
		return nil
	}
	if src := provider.SourceByAny(source); src != nil && src.AlbumDetail != nil && !src.PrimaryAlbum {
		return src.AlbumDetail(cfg, albumID)
	}
	// 主专辑平台走 DetailCache（按 albumID 缓存），未识别的 source 也兜底到主源。
	return AlbumDetailNetease(cfg, albumID)
}

// LoadAlbumMeta 返回库里的专辑规范名；兼容旧库 albums 与 Go 早期 db["album_meta"]。
// SQLite 加载出的两张表都可能非 nil（空表也会返回空 map），这里按内容合并：
// 先铺旧表，再用新表覆盖同 id，避免新表只有一条记录时丢掉旧表其余条目。
// LoadAlbumMetaTyped 读取类型化专辑表（新格式 albums 覆盖旧格式 album_meta）。
// 需要 raw map 的旧接口与合并逻辑继续走 LoadAlbumMeta 兼容包装。
func LoadAlbumMetaTyped() map[string]model.Album {
	m := map[string]model.Album{}
	store.DbRead(func(lib *model.Library) {
		for id, a := range lib.AlbumMeta {
			m[id] = a
		}
		for id, a := range lib.Albums {
			m[id] = a
		}
	})
	return m
}

func LoadAlbumMeta() map[string]any {
	tbl := LoadAlbumMetaTyped()
	m := make(map[string]any, len(tbl))
	for id, a := range tbl {
		m[id] = a.Obj()
	}
	return m
}

func SaveAlbumMeta(albumID string, meta model.AlbumMetaFields) error {
	// 先拷贝再盖时间戳，避免回写调用方传入的 meta 对象。
	cp := core.CopyObj(meta)
	cp["ts"] = time.Now().Unix()
	err := store.DbChange(func(_ *model.Library, ch *store.Change) {
		ch.SetAlbum(albumID, model.AlbumFromObj(cp))
	})
	return err
}

// DeleteAlbumMeta 取消专辑的平台匹配：同时清理新格式 albums 与旧格式
// album_meta，避免旧库残留导致取消后又被读回来。只删匹配元数据，不动音频
// 标签、不改扫描分组口径；重新打开时该专辑回到「待确认/未匹配」。
func DeleteAlbumMeta(albumIDs ...string) error {
	err := store.DbChange(func(_ *model.Library, ch *store.Change) {
		for _, id := range albumIDs {
			ch.DelAlbum(id)
			ch.DelAlbumMeta(id)
		}
	})
	return err
}

// albumQueryHint 提取用于平台检索的干净专辑名。
// 曲库的 album_name 是显示名，缺 album 标签时会被写成「未分类专辑（真实目录名）」；
// 直接拿它去搜平台，CleanAlbumName 会把整段括号当噪声清掉，只剩「未分类专辑」，
// 搜出一堆无关结果（实测匹配度仅 0.303）。这里优先用标签/目录原值，并剥离兜底前缀。
func albumQueryHint(first map[string]any, albumNameQ string) string {
	if q := strings.TrimSpace(albumNameQ); q != "" {
		// 用户手动查询框里可能残留兜底显示名，也一并剥离。
		return stripFallbackPrefix(q)
	}
	for _, k := range []string{"tag_album", "album"} {
		if v := strings.TrimSpace(core.Str(first[k])); v != "" {
			return stripFallbackPrefix(v)
		}
	}
	return stripFallbackPrefix(strings.TrimSpace(core.Str(first["album_name"])))
}

// stripFallbackPrefix 把「未分类专辑（X）」/「未分类专辑 (X)」还原为 X；
// 其它名字原样返回。
func stripFallbackPrefix(s string) string {
	s = strings.TrimSpace(s)
	// 支持全角括号和半角括号（半角前可能有空格，如「未分类专辑 (25)」）。
	for _, pair := range [][2]string{{"未分类专辑（", "）"}, {"未分类专辑(", ")"}, {"未分类专辑 (", ")"}} {
		if strings.HasPrefix(s, pair[0]) && strings.HasSuffix(s, pair[1]) && len(s) > len(pair[0])+len(pair[1]) {
			inner := strings.TrimSpace(s[len(pair[0]) : len(s)-len(pair[1])])
			if inner != "" {
				return inner
			}
		}
	}
	return s
}

// AlbumVersionsForAPI 同步返回 /api/album/versions 的结果，字段保持兼容。
func AlbumVersionsForAPI(cfg *provider.Runtime, albumID, albumNameQ, artistQ, platforms string) map[string]any {
	tracks := albumTracksOf(albumID)
	if len(tracks) == 0 {
		return albumVersionsMissing(albumID, albumNameQ, artistQ)
	}
	// 库里的 artist/tag_album 可能是扫描时标签为空、用多层目录名兜底留下的旧值，
	// 所以检索前按 path 实时读一次真实标签纠正，不必全库重扫（path 来自库记录可信）。
	first := realTagsForTrack(tracks[0])
	who := albumArtistQuery(first, artistQ)
	hint := albumQueryHint(first, albumNameQ)
	localTitles := albumLocalTitles(tracks)
	plats := albumPlatformFilter(platforms)
	versions := albumVersionsPy(cfg, who, hint, localTitles, len(tracks), 8, 16, plats)
	versionsAny := make([]interface{}, 0, len(versions))
	for _, v := range versions {
		versionsAny = append(versionsAny, v)
	}
	return map[string]any{
		"album_id": albumID, "hint": core.Str(first["album_name"]), "query": hint, "artist": who,
		"local_count": len(tracks), "local_titles": core.ToAnySlice(localTitles),
		"current": albumMetaFor(albumID), "versions": versionsAny,
		"artist_albums": albumArtistAlbums(cfg, who, hint, plats),
	}
}

// albumTracksOf 取这张专辑在库里的全部曲目（按 album_id 匹配）。
func albumTracksOf(albumID string) []map[string]any {
	var tracks []map[string]any
	for _, t := range TrackList() {
		if core.Str(t["album_id"]) == albumID {
			tracks = append(tracks, t)
		}
	}
	return tracks
}

// albumVersionsMissing 是专辑已不在曲库时的返回体。
// 不能返回 nil：JSON 会变成 null，前端读 versions.length 会直接报
// “Cannot read properties of null (reading 'length')”。给空数组和明确原因。
func albumVersionsMissing(albumID, albumNameQ, artistQ string) map[string]any {
	return map[string]any{"album_id": albumID, "error": "这张专辑已不在曲库里，请先重新扫描音乐库",
		"versions": []interface{}{}, "artist_albums": []interface{}{},
		"local_count": 0, "local_titles": []interface{}{}, "current": map[string]any{},
		"hint": albumNameQ, "query": albumNameQ, "artist": artistQ}
}

// albumMetaFor 取库里已存的专辑元数据，没有就给空对象（前端按空值处理）。
func albumMetaFor(albumID string) map[string]any {
	if m, ok := LoadAlbumMeta()[albumID].(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

// albumArtistQuery 决定用谁去平台检索：前端显式传的艺人优先；
// 否则用音频标签原值 —— album_artist 是归一化后的 Main，旧库里可能被
// featCutRe 误截断（"Taylor Swi"），拿它搜平台会失配。
func albumArtistQuery(first map[string]any, artistQ string) string {
	if who := strings.TrimSpace(artistQ); who != "" {
		return who
	}
	for _, k := range []string{"tag_artist", "artist", "album_artist"} {
		if v := strings.TrimSpace(core.Str(first[k])); v != "" {
			return v
		}
	}
	return ""
}

// albumLocalTitles 取本地曲目名用于与平台曲目表比对。和 first 一样实时读一次
// 真实标签：老库里 title 可能是标签空时用文件名兜底留下的歌手名，拿去比对会 0 命中。
func albumLocalTitles(tracks []map[string]any) []string {
	titles := make([]string, 0, len(tracks))
	for _, t := range tracks {
		t = realTagsForTrack(t)
		ti := core.Str(t["title"])
		if ti == "" {
			ti = core.Str(t["name"])
		}
		titles = append(titles, ti)
	}
	return titles
}

// albumPlatformFilter 把前端的平台参数转成候选展示名：空或 all 表示不限平台。
func albumPlatformFilter(platforms string) []string {
	if platforms == "" || platforms == "all" {
		return nil
	}
	var plats []string
	for _, p := range strings.Split(platforms, ",") {
		src := provider.SourceByAny(strings.TrimSpace(p))
		if src == nil || src.AlbumDetail == nil {
			continue // 不认识或没有专辑能力的平台直接忽略，不再静默兜底
		}
		if !core.Contains(plats, src.Label) {
			plats = append(plats, src.Label)
		}
	}
	return plats
}

// albumArtistAlbums 组装「同艺人的其它专辑」：先取通用检索结果，
// 再按平台补一批「歌手专辑」里与检索词相近的（与 1.8.38 app.py 一致）。
func albumArtistAlbums(cfg *provider.Runtime, who, hint string, plats []string) []interface{} {
	out := []interface{}{}
	for _, a := range albumSearchArtist(cfg, who, 12) {
		if a.Artist != "" && core.PSim(who, a.Artist) < 0.5 {
			continue
		}
		out = append(out, map[string]any{"source": a.Source, "id": a.ID, "name": a.Name,
			"artist": a.Artist, "size": a.Size, "year": a.Year})
	}
	extra := []interface{}{}
	for _, plat := range plats {
		src := provider.SourceByAny(plat)
		if src == nil || src.ArtistAlbums == nil {
			continue
		}
		for _, a := range artistAlbumsCached(cfg, src, who, 0) {
			if hint != "" && core.PSim(hint, a.Name) >= 0.55 {
				extra = append(extra, map[string]any{"source": a.Source, "id": a.ID, "name": a.Name,
					"artist": a.Artist, "size": a.Size, "year": a.Year})
			}
		}
	}
	if len(extra) > 8 {
		extra = extra[:8]
	}
	return append(out, extra...)
}

// ResolveAlbums 批量规范化（同步版本，供全自动任务内部复用）。
func ResolveAlbums(cfg *provider.Runtime, albumIDs []string, force bool) (map[string]any, map[string]any) {
	items, failed, _ := ResolveAlbumsEx(cfg, albumIDs, force, nil, nil, nil)
	return items, failed
}

func MergeResolvedAlbumChanges(cur, changed, items map[string]any) {
	for k, v := range changed {
		if existing, _ := cur[k].(map[string]any); existing != nil {
			manual, _ := existing["manual"].(bool)
			locked, _ := existing["tag_locked"].(bool)
			if (manual || locked) && core.Str(existing["name"]) != "" {
				items[k] = core.Str(existing["name"])
				continue
			}
			// 即便允许覆盖元数据，也要把用户的「标签锁定」原样带过去：
			// 锁的是标签，不是专辑匹配结果，换匹配不该顺手解锁。
			if m, ok := v.(map[string]any); ok && locked {
				m = core.CopyObj(m)
				m["tag_locked"] = true
				if reason := core.Str(existing["tag_lock_reason"]); reason != "" {
					m["tag_lock_reason"] = reason
				}
				cur[k] = m
				continue
			}
		}
		if m, ok := v.(map[string]any); ok {
			cur[k] = core.CopyObj(m)
		} else {
			cur[k] = v
		}
	}
}

// ResolveAlbumsEx 在批量规范化基础上支持进度回调与取消检查。
// onProgress(done, total) 在每张专辑处理前调用；cancelled 返回 true 时提前中止，
// 已解析成功的专辑仍会落盘，避免丢失中途结果。
func ResolveAlbumsEx(cfg *provider.Runtime, albumIDs []string, force bool,
	onProgress func(done, total int), cancelled func() bool,
	onMatched func(albumID string, meta map[string]any)) (map[string]any, map[string]any, map[string]any) {
	metas := LoadAlbumMeta()
	// 只记录本次真正解析成功的专辑，写回时按键合并，避免用锁外读到的
	// 整表快照覆盖掉并发的手工保存结果。
	changed := map[string]any{}
	items := map[string]any{}
	failed := map[string]any{}
	failedItems := map[string]any{}
	local := map[string][]map[string]any{}
	var order []string
	for _, t := range TrackList() {
		aid := core.Str(t["album_id"])
		if len(albumIDs) > 0 && !core.Contains(albumIDs, aid) {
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
		existing, _ := metas[aid].(map[string]any)
		_, hasState := existing["state"]
		_, hasSongs := existing["songs"]
		manual, _ := existing["manual"].(bool)
		locked, _ := existing["tag_locked"].(bool)
		// tag_locked 表示用户锁了标签，强制重新匹配也不能动它；
		// 以前只判 manual，锁过的专辑被 force 覆盖后锁字段消失，后续自动刮削
		// 会直接盖掉手工标签。
		if existing != nil && core.Str(existing["name"]) != "" && (manual || locked || (!force && (hasState || hasSongs))) {
			items[aid] = core.Str(existing["name"])
			continue
		}
		// 与 AlbumVersionsForAPI 共用同一套取词：先按 path 实时读一次真实
		// 标签，再优先用 tag_artist/artist 的标签原值（album_artist 是
		// parseArtist 归一化后的 Main，可能已被 feat 截断）。
		// 以前这里直接拿库里的 album_artist + album_name，标签空、被目录名
		// 兜底污染的专辑会带着「其他 / 未分类专辑」去检索，命中率极低；
		// 同一张专辑在「版本查询」里能匹配、在「批量匹配」里却失败。
		first := realTagsForTrack(ts[0])
		artist := ""
		for _, k := range []string{"tag_artist", "artist", "album_artist"} {
			if v := strings.TrimSpace(core.Str(first[k])); v != "" {
				artist = v
				break
			}
		}
		hint := albumQueryHint(first, "")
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
			album := scan.CleanAlbumName(hint)
			failed[aid] = fmt.Sprintf("平台未找到匹配专辑（线索「%s / %s」）", artist, album)
			failedItems[aid] = map[string]any{
				"error_code":   "album_resolve_not_found",
				"error_params": model.NoteParams{"artist": artist, "album": album},
				"error":        failed[aid],
			}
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
	if err := store.DbChange(func(lib *model.Library, ch *store.Change) {
		cur := albumObjMap(lib.Albums)
		legacy := albumObjMap(lib.AlbumMeta)
		// 旧表可能和新表同时有数据（例如用户先手动保存过一张专辑）：
		// 先铺旧表，再用新表覆盖同 id，避免只迁新表而把旧表其余专辑丢掉。
		next := make(map[string]any, len(cur)+len(legacy))
		for k, v := range legacy {
			next[k] = v
		}
		for k, v := range cur {
			next[k] = v
		}
		MergeResolvedAlbumChanges(next, changed, items)
		for k := range changed {
			if rec, ok := next[k].(map[string]any); ok {
				ch.SetAlbum(k, model.AlbumFromObj(rec))
			}
		}
		// 新表没有、旧表才有的条目一并迁入新表；同 id 时不覆盖较新的新表记录。
		for k, v := range legacy {
			if _, exists := cur[k]; exists {
				continue
			}
			if _, updated := changed[k]; updated {
				continue
			}
			if rec, ok := v.(map[string]any); ok {
				ch.SetAlbum(k, model.AlbumFromObj(rec))
			}
		}
		// 旧版把匹配结果存在 album_meta 表下；新表接管后旧表必须一起清掉，
		// 否则别处按旧键回读会拿到过期结果（与 DeleteAlbumMeta 保持一致）。
		if len(legacy) > 0 {
			ch.DropTable("album_meta")
		}
	}); err != nil {
		for aid := range changed {
			delete(items, aid)
			failed[aid] = "保存失败：" + err.Error()
			failedItems[aid] = map[string]any{
				"error_code":   "album_resolve_save_failed",
				"error_params": core.DetailParams(err),
				"error":        failed[aid],
			}
		}
	}
	return items, failed, failedItems
}
