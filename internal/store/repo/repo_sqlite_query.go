package repo

// 曲库分页查询：直接对 tracks 规范化列做筛选/排序/分页，避免把整个曲库
// 序列化成 JSON 传给前端。旧版 /api/tracks 全量接口与 JSON 回退模式继续保留。

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

const (
	defaultTrackPageSize = 100
	maxTrackPageSize     = 500
	maxTrackPage         = 1_000_000
	// albumDirNormSQL 目录归一化口径：反斜杠换成正斜杠、去掉首尾斜杠。
	// 它同时是生成列 album_dir_norm 的定义（见 repo_sqlite_schema.go），
	// 目录过滤只认这一份表达式，避免 Go 侧再抄一遍。
	albumDirNormSQL = `TRIM(REPLACE(COALESCE(album_dir,''), '\', '/'), '/')`
	// trackSearchSQL 读 search_norm 列：SQLite 的 lower() 只折叠 ASCII，
	// 俄文/德文/希腊文标题用小写关键词搜不到，与 JSON 回退（Go strings.ToLower）
	// 结果不一致。归一化统一在 Go 侧做，写入时落库。
	trackSearchSQL = `COALESCE(search_norm,'')`
	// trackPublicSearchSQL 读访客检索列：口径不含 path，避免命中数泄露部署路径。
	trackPublicSearchSQL = `COALESCE(search_public_norm,'')`
)

// trackOrderTerms 是曲库列表的排序口径。ORDER BY 与排序索引都从这一份拼出来：
// 手写两份必然会漂——索引少一列、多一个 COLLATE，SQLite 就不认，全表排序悄悄回来。
var trackOrderTerms = []string{
	`COALESCE(album_dir,'') COLLATE NOCASE ASC`,
	`COALESCE(album_name,'') COLLATE NOCASE ASC`,
	`CAST(COALESCE(NULLIF(disc,''),'0') AS REAL) ASC`,
	`CAST(COALESCE(NULLIF(track_no,''),'0') AS REAL) ASC`,
	`COALESCE(title,name,'') COLLATE NOCASE ASC`,
	`tkey ASC`,
}

var trackOrderSQL = ` ORDER BY ` + strings.Join(trackOrderTerms, ", ")

// trackOrderIndexSQL 与 trackOrderSQL 逐项同构，让 SQLite 直接顺着索引出页，
// 不再为每一页把整库排一遍。tkey 放最后保证顺序唯一。
var trackOrderIndexSQL = `CREATE INDEX IF NOT EXISTS idx_tracks_order ON tracks(` +
	strings.Join(trackOrderTerms, ", ") + `)`

// trackDirIndexSQL 目录过滤走生成列上的索引，不再全表算表达式。
var trackDirIndexSQL = `CREATE INDEX IF NOT EXISTS idx_tracks_dir_norm ON tracks(album_dir_norm)`

// TrackPageQuery 描述曲库列表的筛选与分页参数。
type TrackPageQuery struct {
	Dir          string
	Q            string
	Lossless     string
	Page         int
	PageSize     int
	WithLossless bool
	IDsOnly      bool
	// PublicSearch 供只读访客查询使用：搜索只匹配不含 path 的公开字段，
	// 并忽略 Dir 过滤，避免通过总数/命中变化反推目录结构。
	PublicSearch bool
}

// LosslessCounts 是全部曲目（仅受目录/搜索词影响）的无损结论分布。
type LosslessCounts struct {
	Real      int `json:"real"`
	Suspect   int `json:"suspect"`
	Fake      int `json:"fake"`
	Unchecked int `json:"unchecked"`
	Total     int `json:"total"`
}

// TrackPageResult 是分页查询结果；Tracks 为类型化曲目，JSON 输出仍按原字段形态。
type TrackPageResult struct {
	Tracks   []model.Track
	Total    int
	Page     int
	PageSize int
	HasMore  bool
	// Skipped 是本页查询中因单行损坏被跳过的记录数；Total 来自 COUNT(*) 仍包含
	// 这些行，前端据此提示「有 N 条损坏记录被跳过」，避免看起来像曲目凭空丢失。
	Skipped        int
	LosslessCounts *LosslessCounts
}

// TrackPage 在 SQLite 索引上执行曲目分页查询；JSON 回退模式在只读内存快照上
// 执行等价的筛选/排序/分页，保证紧急回退时页面仍可正常使用。
func TrackPage(q TrackPageQuery) (TrackPageResult, error) {
	started := time.Now()
	res, err := trackPage(q)
	sqliteStats.trackPage.record(started, err)
	return res, err
}

func trackPage(q TrackPageQuery) (TrackPageResult, error) {
	dbMu.RLock()
	repo := activeRepo()
	if sr, ok := repo.(*sqliteRepo); ok {
		if !sr.ready.Load() {
			// 首次分页可能要建表/迁移：DDL 不能在 dbMu 读锁下跑，否则这段
			// 建表时间会把所有写请求一起挡住。与 DbRead 的懒加载同一套写法：
			// 先放掉读锁、拿写锁把 schema 建好（必要时先迁移旧 JSON），再回到读锁里查询。
			dbMu.RUnlock()
			dbMu.Lock()
			prepErr := sr.prepareQueryReady()
			dbMu.Unlock()
			if prepErr != nil {
				return TrackPageResult{}, prepErr
			}
			dbMu.RLock()
		}
		res, err := sr.queryTrackPage(q)
		dbMu.RUnlock()
		return res, err
	}
	dbMu.RUnlock()
	page, size := normalizePage(q.Page, q.PageSize)
	res := TrackPageResult{Page: page, PageSize: size}
	DbRead(func(lib *model.Library) { res = queryTracksMemory(lib, q, res) })
	return res, nil
}

type pageFilter struct {
	where string
	args  []interface{}
	fts   bool // where 里含 tracks_fts MATCH，允许外层走 rowid 主键反查
}

func queryDir(q TrackPageQuery) string {
	if q.PublicSearch {
		return ""
	}
	return normDir(q.Dir)
}

func buildTrackFilter(q TrackPageQuery, includeLossless bool) pageFilter {
	var parts []string
	var args []interface{}
	if dir := queryDir(q); dir != "" {
		// 走生成列 album_dir_norm 的索引：等值 + 前缀区间。
		// 为什么不用 substr(…,1,length(?)+1)=?：表达式比较用不上索引，5 万首每次点目录
		// 都要全表扫一遍（实测 57 ms）。dir+"/" 到 dir+"0" 正好覆盖「dir/ 开头的全部」，
		// 因为 '/' 是 0x2F、'0' 是 0x30。
		parts = append(parts, "(album_dir_norm = ? OR (album_dir_norm >= ? AND album_dir_norm < ?))")
		args = append(args, dir, dir+"/", dir+"0")
	}
	if needle := strings.ToLower(core.FoldWidth(strings.TrimSpace(q.Q))); needle != "" {
		// search_norm / search_public_norm 已在写入时统一小写并折叠全半角，用 instr
		// 做字面量子串匹配：不需要 LIKE 的通配符转义和 ASCII 大小写逐字符比较，
		// 短关键词全表扫描实测快约 10%~15%，且 % / _ / \ 都是普通字符。
		searchCol := trackSearchSQL
		if q.PublicSearch {
			searchCol = trackPublicSearchSQL
		}
		parts = append(parts, `instr(`+searchCol+`, ?) > 0`)
		args = append(args, needle)
	}
	if includeLossless {
		if cond, largs := losslessCond(q.Lossless); cond != "" {
			parts = append(parts, cond)
			args = append(args, largs...)
		}
	}
	if len(parts) == 0 {
		return pageFilter{}
	}
	return pageFilter{where: " WHERE " + strings.Join(parts, " AND "), args: args}
}

func normDir(s string) string {
	s = strings.ReplaceAll(s, "\\", "/")
	return strings.Trim(s, "/")
}

// trackFTSReady 探测当前库是否具备完整的 FTS5 表与三个同步触发器。
// 结果按 sqliteRepo 缓存；旧库迁移/写连接每次关闭重开都复用这份判断。
func (r *sqliteRepo) trackFTSReady() bool {
	switch r.ftsState.Load() {
	case 1:
		return true
	case 2:
		return false
	}
	var n int
	err := r.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master
		WHERE (type='table' AND name='tracks_fts')
		   OR (type='trigger' AND name IN ('tracks_fts_ai','tracks_fts_ad','tracks_fts_au'))`).Scan(&n)
	if err != nil {
		// 瞬时 SQLITE_BUSY/IO 错误不能写成「永久没有 FTS」：否则本进程内所有
		// 长关键词查询都会一直回退全表扫描，直到重启。
		return false
	}
	if n == 4 {
		r.ftsState.Store(1)
		return true
	}
	r.ftsState.Store(2)
	return false
}

// ftsMatchArg 把 >=3 个字符的关键词转成 FTS5 短语查询。1~2 个字符低于
// trigram 最小长度，仍走 instr 全表扫描；目录+关键词已有目录索引先收窄，
// 也保持 instr，避免两种过滤计划打架。
func (r *sqliteRepo) ftsMatchArg(q TrackPageQuery) (string, bool) {
	if queryDir(q) != "" || !r.trackFTSReady() {
		return "", false
	}
	needle := strings.ToLower(core.FoldWidth(strings.TrimSpace(q.Q)))
	if utf8.RuneCountInString(needle) < 3 {
		return "", false
	}
	return `"` + strings.ReplaceAll(needle, `"`, `""`) + `"`, true
}

// pageFilterFor 为分页查询生成过滤条件；十万级曲库的裸关键词且长度够 3 时
// 先用 FTS5 trigram 子查询拿到候选 rowid，再回表排序分页。
func (r *sqliteRepo) pageFilterFor(q TrackPageQuery, includeLossless bool) pageFilter {
	match, ok := r.ftsMatchArg(q)
	if !ok {
		return buildTrackFilter(q, includeLossless)
	}
	baseQ := TrackPageQuery{Dir: q.Dir, Lossless: q.Lossless, PublicSearch: q.PublicSearch}
	if q.PublicSearch {
		// FTS 的 search_norm 含 path，只作候选集；访客还必须命中公开字段列。
		baseQ.Q = q.Q
	}
	base := buildTrackFilter(baseQ, includeLossless)
	cond := `rowid IN (SELECT rowid FROM tracks_fts WHERE tracks_fts MATCH ?)`
	if base.where == "" {
		return pageFilter{where: " WHERE " + cond, args: []interface{}{match}, fts: true}
	}
	return pageFilter{where: base.where + " AND " + cond, args: append(base.args, match), fts: true}
}

func losslessCond(raw string) (string, []interface{}) {
	lv := strings.ToLower(strings.TrimSpace(raw))
	switch lv {
	case "", "all":
		return "", nil
	case "unchecked", "unknown":
		return `(COALESCE(lossless_level,'') IN ('', 'unknown'))`, nil
	case "real", "ok":
		return `lossless_level IN ('real', 'ok')`, nil
	default:
		return `lossless_level = ?`, []interface{}{lv}
	}
}

func normalizePage(page, size int) (int, int) {
	if page < 1 {
		page = 1
	}
	if size <= 0 {
		size = defaultTrackPageSize
	}
	if size > maxTrackPageSize {
		size = maxTrackPageSize
	}
	// 页码上限：超大 page 会让 (page-1)*size 有符号溢出成负 offset，
	// SQLite 把负 OFFSET 当 0，返回首页却回显超大页码。
	if page > maxTrackPage {
		page = maxTrackPage
	}
	return page, size
}

// safeOffset 计算分页 offset，乘法溢出（负）时返回 ok=false，由调用方按空页处理。
func safeOffset(page, size int) (int, bool) {
	if page <= 1 {
		return 0, true
	}
	off := (page - 1) * size
	if off < 0 {
		return 0, false
	}
	return off, true
}

// trackScanFrom 决定分页查询从哪张表引用取数（带不带 NOT INDEXED）。
//
// 加了 idx_tracks_order 之后，SQLite 遇到「WHERE 里有它服务不了的条件」会挑
// 「沿排序索引顺序走 + 逐行回表判条件」，命中稀疏时等于走完整库：
// 5 万首里搜一个只命中 11 条的词，实测 158 ms；直接扫表反而 25 ms。
// 目录条件是前缀区间，几百行就收窄完（<1 ms），仍然交给索引。
// 无损「未检测」用 COALESCE 包着判不了索引，同样按扫表处理。
func trackScanFrom(q TrackPageQuery, flt pageFilter) string {
	if flt.where == "" || queryDir(q) != "" {
		return "tracks"
	}
	// FTS 子查询给出候选 rowid，外层必须允许走 INTEGER PRIMARY KEY 反查；
	// 继续加 NOT INDEXED 会迫使 SQLite 扫完整张 tracks 去验证 rowid IN。
	if flt.fts {
		return "tracks"
	}
	if strings.TrimSpace(q.Q) != "" {
		return "tracks NOT INDEXED"
	}
	switch strings.ToLower(strings.TrimSpace(q.Lossless)) {
	case "unchecked", "unknown":
		return "tracks NOT INDEXED"
	}
	return "tracks"
}

func (r *sqliteRepo) queryTrackPage(q TrackPageQuery) (TrackPageResult, error) {
	r.opMu.Lock()
	defer r.opMu.Unlock()
	if err := r.openLocked(); err != nil {
		return TrackPageResult{}, err
	}
	defer r.closeAfterOpLocked()
	page, size := normalizePage(q.Page, q.PageSize)
	res := TrackPageResult{Page: page, PageSize: size}
	if q.IDsOnly {
		return r.queryTrackIDs(q, res)
	}
	base := r.pageFilterFor(q, false)
	flt := r.pageFilterFor(q, true)
	if err := r.fillPageTotals(q, base, flt, &res); err != nil {
		return res, fmt.Errorf("count tracks: %w", err)
	}
	offset, okOff := safeOffset(page, size)
	if !okOff {
		// 页码/溢出导致负 offset：按空页返回，不用负 OFFSET 误回首页。
		res.HasMore = false
		return res, nil
	}
	query := fmt.Sprintf(`SELECT %s FROM %s%s%s LIMIT ? OFFSET ?`, selectTrackColumns, trackScanFrom(q, flt), flt.where, trackOrderSQL) // #nosec G201 -- where/排序列/表名只由固定片段拼装，值全走占位符
	args := append(append([]interface{}{}, flt.args...), size, offset)
	rows, err := r.db.Query(query, args...)
	if err != nil {
		return res, fmt.Errorf("query tracks: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		_, rec, serr := scanTrackRow(rows)
		if serr != nil {
			// 坏行口径与 Load/loadTrackRows 保持一致：跳过该行，不让整页 500。
			res.Skipped++
			continue
		}
		res.Tracks = append(res.Tracks, codec.TrackFromObj(rec))
	}
	if err := rows.Err(); err != nil {
		return res, err
	}
	if res.Skipped > 0 {
		r.warnSkippedTrackRows(res.Skipped)
	}
	// 用实际查询窗口 [offset, offset+size) 判断是否还有下一页：坏行被跳过时
	// len(res.Tracks) 小于 size，继续用 offset+len 会把最后一页再算成「还有更多」。
	res.HasMore = offset+size < res.Total
	return res, nil
}

func (r *sqliteRepo) warnSkippedTrackRows(n int) {
	now := time.Now().Unix()
	last := r.skipWarnAt.Load()
	if now-last < 60 || !r.skipWarnAt.CompareAndSwap(last, now) {
		return
	}
	logf("WARN", fmt.Sprintf("分页查询跳过 %d 条损坏曲目记录（总数仍含损坏行）", n))
}

func (r *sqliteRepo) queryTrackIDs(q TrackPageQuery, res TrackPageResult) (TrackPageResult, error) {
	flt := r.pageFilterFor(q, true)
	query := `SELECT tkey, COALESCE(id,''), COALESCE(album_id,''), COALESCE(album_dir,'') FROM ` + trackScanFrom(q, flt) + flt.where + trackOrderSQL // #nosec G202 -- where/排序列/表名只由固定片段拼装，值全走占位符
	rows, err := r.db.Query(query, flt.args...)
	if err != nil {
		return res, fmt.Errorf("query track ids: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var tkey, id, albumID, albumDir string
		if err := rows.Scan(&tkey, &id, &albumID, &albumDir); err != nil {
			return res, err
		}
		if id == "" {
			id = tkey
		}
		res.Tracks = append(res.Tracks, idOnlyTrack(id, albumID, albumDir))
	}
	if err := rows.Err(); err != nil {
		return res, err
	}
	res.Total = len(res.Tracks)
	res.PageSize = res.Total
	return res, nil
}

func (r *sqliteRepo) queryLosslessCounts(base pageFilter) (*LosslessCounts, error) {
	rows, err := r.db.Query(`SELECT COALESCE(lossless_level,''), COUNT(*) FROM tracks`+base.where+` GROUP BY 1`, base.args...) // #nosec G202 -- where 只由固定片段拼装，值全走占位符
	if err != nil {
		return nil, fmt.Errorf("query lossless counts: %w", err)
	}
	defer rows.Close()
	c := &LosslessCounts{}
	for rows.Next() {
		var lv string
		var n int
		if err := rows.Scan(&lv, &n); err != nil {
			return nil, err
		}
		c.Total += n
		switch strings.ToLower(strings.TrimSpace(lv)) {
		case "real", "ok":
			c.Real += n
		case "suspect":
			c.Suspect += n
		case "fake":
			c.Fake += n
		default:
			c.Unchecked += n
		}
	}
	return c, rows.Err()
}

// selectTrackColumns 在包初始化时按 trackColumns 拼一次，分页查询不再每页重建。
var selectTrackColumns = func() string {
	cols := make([]string, 0, len(trackColumns))
	for _, c := range trackColumns {
		cols = append(cols, c.name)
	}
	return strings.Join(cols, ",")
}()

func matchBaseTrack(t model.Track, dir, needle string, public bool) bool {
	tdir := normDir(t.AlbumDir)
	if dir != "" && tdir != dir && !strings.HasPrefix(tdir, dir+"/") {
		return false
	}
	if needle == "" {
		return true
	}
	hay := t.Title + " " + t.Name + " " + t.AlbumName + " " + t.Artist
	if !public {
		hay += " " + t.Path
	}
	return strings.Contains(strings.ToLower(core.FoldWidth(hay)), needle)
}

func matchLosslessFilter(level, filter string) bool {
	lv := strings.ToLower(strings.TrimSpace(filter))
	switch lv {
	case "", "all":
		return true
	case "unchecked", "unknown":
		return level == "" || level == "unknown"
	case "real", "ok":
		return level == "real" || level == "ok"
	default:
		return level == lv
	}
}

func safeFloat(v interface{}) float64 {
	f, _ := strconv.ParseFloat(strings.TrimSpace(core.Str(v)), 64)
	return f
}

func memoryTrackLess(a, b model.Track) bool {
	return memoryTrackLessWithKey(a, a.ID, b, b.ID)
}

// memoryTrackLessWithKey 的最后一级 tie-break 与 SQLite 的 tkey ASC 对齐：
// JSON 曲库的 map 键就是 SQLite 的 tkey，正常情况下与 Track.ID 相同，但脏数据或
// 迁移旧库时可能不同，所以回退路径必须显式传 map 键进来。
func memoryTrackLessWithKey(a model.Track, akey string, b model.Track, bkey string) bool {
	ad, bd := strings.ToLower(a.AlbumDir), strings.ToLower(b.AlbumDir)
	if ad != bd {
		return ad < bd
	}
	an, bn := strings.ToLower(a.AlbumName), strings.ToLower(b.AlbumName)
	if an != bn {
		return an < bn
	}
	// 碟号在 typed Track.Disc 里（历史 Extra 仅保存未知字段），不能去 Extra["disc"] 找，
	// 否则内存回退排序的碟号恒为 0，与 SQLite 多碟排序不一致。
	if da, db := safeFloat(a.Disc), safeFloat(b.Disc); da != db {
		return da < db
	}
	if na, nb := safeFloat(a.TrackNo), safeFloat(b.TrackNo); na != nb {
		return na < nb
	}
	at, bt := a.Title, b.Title
	if at == "" {
		at = a.Name
	}
	if bt == "" {
		bt = b.Name
	}
	if !strings.EqualFold(at, bt) {
		return strings.ToLower(at) < strings.ToLower(bt)
	}
	// 稳定 tie-breaker：标题/曲目号都相同再按 tkey 升序，避免跨页重复或漏曲。
	return akey < bkey
}

func losslessLevelTrack(t model.Track) string {
	if lm := t.Lossless; lm != nil {
		if lv := strings.ToLower(strings.TrimSpace(lm.Level)); lv != "" {
			return lv
		}
	}
	for _, is := range t.Issues {
		if is.Code == "fake_lossless" {
			return "fake"
		}
	}
	return ""
}

// memoryTrackRow 保留曲库 map 键（SQLite 的 tkey），供回退排序与 SQLite tie-break 对齐。
type memoryTrackRow struct {
	key   string
	track model.Track
}

func collectMemoryTracks(lib *model.Library, q TrackPageQuery) ([]memoryTrackRow, []memoryTrackRow) {
	dir := queryDir(q)
	// 口径必须跟 SQLite 路径和 matchBaseTrack 的 haystack 一把尺：
	// 那边都折了全角，needle 只小写的话输入全角「ＡＢ」在内存回退里永远搜不到。
	needle := strings.ToLower(core.FoldWidth(strings.TrimSpace(q.Q)))
	var all, filtered []memoryTrackRow
	if lib == nil {
		return all, filtered
	}
	for key, t := range lib.Tracks {
		if !matchBaseTrack(t, dir, needle, q.PublicSearch) {
			continue
		}
		row := memoryTrackRow{key: key, track: t}
		all = append(all, row)
		if matchLosslessFilter(losslessLevelTrack(t), q.Lossless) {
			filtered = append(filtered, row)
		}
	}
	return all, filtered
}

func memoryLosslessCounts(all []memoryTrackRow) *LosslessCounts {
	c := &LosslessCounts{}
	for _, row := range all {
		c.Total++
		switch losslessLevelTrack(row.track) {
		case "real", "ok":
			c.Real++
		case "suspect":
			c.Suspect++
		case "fake":
			c.Fake++
		default:
			c.Unchecked++
		}
	}
	return c
}

func idOnlyTrack(id, albumID, albumDir string) model.Track {
	// raw 保留空 album_id/album_dir 键，输出与旧 Obj 结果逐字段一致。
	return codec.TrackFromObj(map[string]any{
		"id": id, "album_id": albumID, "album_dir": albumDir,
	})
}

func memoryIDTracks(filtered []memoryTrackRow) []model.Track {
	out := make([]model.Track, 0, len(filtered))
	for _, row := range filtered {
		t := row.track
		out = append(out, idOnlyTrack(t.ID, t.AlbumID, t.AlbumDir))
	}
	return out
}

func paginateMemory(filtered []model.Track, res TrackPageResult) TrackPageResult {
	res.Total = len(filtered)
	start, _ := safeOffset(res.Page, res.PageSize)
	if start > len(filtered) {
		start = len(filtered)
	}
	end := start + res.PageSize
	if end > len(filtered) {
		end = len(filtered)
	}
	for _, t := range filtered[start:end] {
		res.Tracks = append(res.Tracks, t.Clone())
	}
	res.HasMore = end < res.Total
	return res
}

// queryTracksMemory 是 JSON 回退模式的查询实现，字段口径与 SQL 路径保持一致。
func queryTracksMemory(lib *model.Library, q TrackPageQuery, res TrackPageResult) TrackPageResult {
	all, filtered := collectMemoryTracks(lib, q)
	if q.WithLossless {
		res.LosslessCounts = memoryLosslessCounts(all)
	}
	if q.IDsOnly {
		res.Tracks = memoryIDTracks(filtered)
		res.Total = len(res.Tracks)
		res.PageSize = res.Total
		return res
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		return memoryTrackLessWithKey(filtered[i].track, filtered[i].key, filtered[j].track, filtered[j].key)
	})
	tracks := make([]model.Track, len(filtered))
	for i := range filtered {
		tracks[i] = filtered[i].track
	}
	return paginateMemory(tracks, res)
}
