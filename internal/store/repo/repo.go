package repo

// 曲库持久层的抽象层：内存里保留类型化的 *model.Library 快照，
// Repo 只负责「读入整库」和「按差集增量落盘」，业务代码完全不感知
// 底层是 JSON 文件还是 SQLite。map 形态只在实现里做序列化边界转换。

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/envkeys"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

var (
	// ErrRepoNotExist 表示曲库尚未初始化（首次启动），调用方应按空库启动。
	ErrRepoNotExist = errors.New("曲库文件不存在")
	// ErrRepoCorrupt 表示曲库读到了但解析失败或结构异常，调用方应改名留档并进入写保护。
	ErrRepoCorrupt = errors.New("曲库文件损坏或结构异常")
	// ErrRepoReadFail 表示 I/O 失败（权限、存储池离线、文件被锁），原文件仍在，不能改名。
	ErrRepoReadFail = errors.New("曲库文件读取失败")
	// ErrRepoReplaced 表示运行期间 SQLite 库文件被外部删除/截断/替换并已重建空库，
	// 增量写入可能丢失旧数据，必须等整库快照重写或重新加载后再写。
	ErrRepoReplaced = errors.New("曲库文件已被外部替换或重建，需要整库重写")
	// ErrSchemaTooNew 表示 SQLite 库的 schema 版本高于当前程序支持的上限：
	// 数据可能来自更新版本的 MusicLibDoc，旧程序必须以只读失败关闭，绝不能降级改写。
	ErrSchemaTooNew = errors.New("曲库数据库版本高于当前程序支持")
)

// Repo 是曲库持久层接口。实现必须保证 Save 是原子的：
// 要么整批变更全部落盘，要么一个都不落。
type Repo interface {
	// Name 用于日志和状态展示（json / sqlite）。
	Name() string
	// Load 读入整库。首次启动返回 ErrRepoNotExist。
	Load() (*model.Library, error)
	// Save 把 prev→next 的差集落盘。prev 为 nil 表示全库替换。
	Save(prev, next *model.Library) error
	// SaveChange 按显式变更集落盘，不再对整库做差异比较。
	// base 是当前内存里的整库快照：JSON 回退模式要靠它整份重写，SQLite 模式
	// 只按变更集写变化的行，用不到这份快照（实现里显式忽略）。
	SaveChange(base *model.Library, ch *Change) error
	// BackupCorrupt 把损坏的库文件改名留档，返回留档路径。
	BackupCorrupt() (string, error)
	Close() error
}

// SQLiteOpStats 是一类 SQLite 顶层操作的累计耗时与次数，供 /debug/metrics 使用。
type SQLiteOpStats struct {
	Calls   uint64 `json:"calls"`
	Errors  uint64 `json:"errors"`
	LastMS  uint64 `json:"last_ms"`
	TotalMS uint64 `json:"total_ms"`
	MaxMS   uint64 `json:"max_ms"`
}

// SQLiteStats 汇总曲库读写与分页查询的耗时，毫秒取整（不足 1ms 记 0）。
type SQLiteStats struct {
	Load          SQLiteOpStats `json:"load"`
	Save          SQLiteOpStats `json:"save"`
	SaveChange    SQLiteOpStats `json:"save_change"`
	BackupCorrupt SQLiteOpStats `json:"backup_corrupt"`
	TrackPage     SQLiteOpStats `json:"track_page"`
}

type sqliteOpCounter struct {
	calls   atomic.Uint64
	errors  atomic.Uint64
	lastMS  atomic.Uint64
	totalMS atomic.Uint64
	maxMS   atomic.Uint64
}

func (c *sqliteOpCounter) record(started time.Time, err error) {
	ms := uint64(time.Since(started).Milliseconds()) // #nosec G115 -- 耗时由单调时钟计算，非负
	c.calls.Add(1)
	if err != nil {
		c.errors.Add(1)
	}
	c.lastMS.Store(ms)
	c.totalMS.Add(ms)
	for {
		old := c.maxMS.Load()
		if ms <= old || c.maxMS.CompareAndSwap(old, ms) {
			break
		}
	}
}

func (c *sqliteOpCounter) snapshot() SQLiteOpStats {
	return SQLiteOpStats{
		Calls: c.calls.Load(), Errors: c.errors.Load(), LastMS: c.lastMS.Load(),
		TotalMS: c.totalMS.Load(), MaxMS: c.maxMS.Load(),
	}
}

var sqliteStats struct {
	load          sqliteOpCounter
	save          sqliteOpCounter
	saveChange    sqliteOpCounter
	backupCorrupt sqliteOpCounter
	trackPage     sqliteOpCounter
}

// SQLiteStatsSnapshot 返回 SQLite 操作耗时快照。
func SQLiteStatsSnapshot() SQLiteStats {
	return SQLiteStats{
		Load: sqliteStats.load.snapshot(), Save: sqliteStats.save.snapshot(),
		SaveChange: sqliteStats.saveChange.snapshot(), BackupCorrupt: sqliteStats.backupCorrupt.snapshot(),
		TrackPage: sqliteStats.trackPage.snapshot(),
	}
}

// ---------------- 变更差集 ----------------

// Change 描述一次写库要落盘的内容。
// 三张主表按 id 记录增删改（nil 表示删除该条）；
// MetaSet / MetaDel 记录其余顶层字段（updated、rev、stats、orphans 等）。
type Change struct {
	Tracks    map[string]*model.Track
	Albums    map[string]*model.Album
	AlbumMeta map[string]*model.Album
	MetaSet   map[string]interface{}
	MetaDel   []string
	// DropTables 标记整张主表清空（仅 tracks/albums/album_meta）。
	DropTables map[string]bool
}

func newChange() *Change {
	return &Change{
		Tracks:    map[string]*model.Track{},
		Albums:    map[string]*model.Album{},
		AlbumMeta: map[string]*model.Album{},
		MetaSet:   map[string]interface{}{},
	}
}

func (c *Change) Empty() bool {
	return len(c.Tracks) == 0 && len(c.Albums) == 0 && len(c.AlbumMeta) == 0 &&
		len(c.MetaSet) == 0 && len(c.MetaDel) == 0 && len(c.DropTables) == 0
}

// isTableKey 判断顶层键是否是三张按 id 存的表之一。
func isTableKey(k string) bool {
	switch k {
	case "tracks", "albums", "album_meta":
		return true
	}
	return false
}

// albumChangeMap 取变更集里某张专辑表的目标 map（albums / album_meta 共用一套类型）。
func albumChangeMap(c *Change, kind string) map[string]*model.Album {
	if kind == "albums" {
		return c.Albums
	}
	return c.AlbumMeta
}

// albumLibMap 取整库快照里的专辑表（albums / album_meta）。
func albumLibMap(lib *model.Library, kind string) map[string]model.Album {
	if lib == nil {
		return nil
	}
	if kind == "albums" {
		return lib.Albums
	}
	return lib.AlbumMeta
}

// libraryMeta 把整库里非表字段汇总成顶层键→值的视图，供 diffDB / SQLite
// saveAll 共用。updated / rev 为 0 视为缺省（与 Library.Obj 省略口径一致）。
func libraryMeta(lib *model.Library) map[string]interface{} {
	if lib == nil {
		return map[string]interface{}{}
	}
	out := make(map[string]interface{}, len(lib.Extra)+4)
	for k, v := range lib.Extra {
		out[k] = v
	}
	if lib.Stats != nil {
		out["stats"] = lib.Stats
	}
	if lib.Orphans != nil {
		out["orphans"] = lib.Orphans
	}
	if lib.Updated != 0 {
		out["updated"] = lib.Updated
	}
	if lib.Rev != 0 {
		out["rev"] = lib.Rev
	}
	return out
}

// diffDB 计算 prev→next 的差集。prev 为 nil 时视为全库替换。
func diffDB(prev, next *model.Library) *Change {
	c := newChange()
	if next == nil {
		return c
	}
	diffTracks(c, prev, next)
	diffAlbums(c, prev, next)
	if prev == nil {
		return c
	}
	diffMeta(c, prev, next)
	return c
}

func diffTracks(c *Change, prev, next *model.Library) {
	for id, t := range next.Tracks {
		if prev != nil {
			if pt, existed := prev.Tracks[id]; existed && reflect.DeepEqual(pt, t) {
				continue
			}
		}
		cp := t.Clone()
		c.Tracks[id] = &cp
	}
	if prev == nil {
		return
	}
	for id := range prev.Tracks {
		if _, keep := next.Tracks[id]; !keep {
			c.Tracks[id] = nil
		}
	}
}

func diffAlbums(c *Change, prev, next *model.Library) {
	for _, kind := range []string{"albums", "album_meta"} {
		var pt map[string]model.Album
		if prev != nil {
			pt = albumLibMap(prev, kind)
		}
		nt := albumLibMap(next, kind)
		out := albumChangeMap(c, kind)
		for id, rec := range nt {
			if prev != nil {
				if old, existed := pt[id]; existed && reflect.DeepEqual(old, rec) {
					continue
				}
			}
			cp := cloneAlbum(rec)
			out[id] = &cp
		}
		if prev == nil {
			continue
		}
		for id := range pt {
			if _, keep := nt[id]; !keep {
				out[id] = nil
			}
		}
	}
}

func diffMeta(c *Change, prev, next *model.Library) {
	nextMeta := libraryMeta(next)
	prevMeta := libraryMeta(prev)
	for k, v := range nextMeta {
		if pv, existed := prevMeta[k]; !existed || !reflect.DeepEqual(pv, v) {
			c.MetaSet[k] = model.CloneValue(v)
		}
	}
	for k := range prevMeta {
		if _, keep := nextMeta[k]; !keep {
			c.MetaDel = append(c.MetaDel, k)
		}
	}
}

// ---------------- 实现选择 ----------------

var (
	repoMu      sync.Mutex
	currentRepo Repo
	repoForPath string
)

// ResetRepo 关闭并丢弃当前实现。路径变更（InitPaths / 测试改写 dbFile）后必须调用。
func ResetRepo() {
	repoMu.Lock()
	old := currentRepo
	currentRepo = nil
	repoForPath = ""
	repoMu.Unlock()
	// 不在持有 repoMu 时等 Close 的 opMu：Load 的 JSON 降级路径会先持 opMu 再取 repoMu。
	if old != nil {
		_ = old.Close()
	}
}

// activeRepo 按当前曲库路径取实现。路径变了就重建，保证测试改写全局路径后立即生效。
func activeRepo() Repo {
	repoMu.Lock()
	path := libraryPath()
	if currentRepo != nil && repoForPath == path {
		r := currentRepo
		repoMu.Unlock()
		return r
	}
	old := currentRepo
	repoForPath = path
	currentRepo = newRepo(path)
	r := currentRepo
	repoMu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	return r
}

// StoreModeFromEnv 读环境变量：MUSICLIB_STORE=json 时退回单文件 JSON 实现，
// 其余情况（含未设置）一律使用 SQLite。回退开关的意义是：出问题时 SSH 改一行
// 环境变量重启即可切回 JSON 实现，不需要换 fpk。
func StoreModeFromEnv() string {
	if strings.ToLower(strings.TrimSpace(os.Getenv(envkeys.MusicLibStore))) == "json" {
		return "json"
	}
	return "sqlite"
}

// OpenRepo 按显式曲库路径构造当前存储模式的实现（不做全局激活，也不打开连接）。
// 供 store.OpenRepo 门面与需要独立打开临时曲库的调用方使用。
func OpenRepo(jsonPath string) Repo {
	return newRepo(jsonPath)
}

func newRepo(jsonPath string) Repo {
	if StoreModeFromEnv() == "json" {
		return &jsonRepo{path: jsonPath}
	}
	// 这里只构造、不打开：一旦在构造阶段 sql.Open，空文件会被提前创建，
	// Load 便再也认不出「该把 tracks.json 迁移过来」。
	return &sqliteRepo{jsonPath: jsonPath, path: sqlitePathOf(jsonPath), reuseConn: reuseSQLiteConn.Load()}
}

// activateJSONFallback 把当前实现换成 JSON。只在 SQLite 因环境原因打不开时使用，
// 属于运行期降级，不是用户选择，所以必须留日志。
func activateJSONFallback(jsonPath string) Repo {
	repoMu.Lock()
	defer repoMu.Unlock()
	r := &jsonRepo{path: jsonPath}
	currentRepo = r
	repoForPath = libraryPath()
	logf("WARN", "SQLite library unavailable; falling back to the JSON implementation")
	return r
}

// sqlitePathOf 把 data/tracks.json 映射成 data/tracks.sqlite，
// 让两种实现共用同一份路径配置。
func sqlitePathOf(jsonPath string) string {
	if strings.HasSuffix(jsonPath, ".json") {
		return strings.TrimSuffix(jsonPath, ".json") + ".sqlite"
	}
	return jsonPath + ".sqlite"
}

// ---------------- SQLite 连接生命周期 ----------------

// 服务进程开启复用后，页面分页查询不再每次 open/PRAGMA/schema 校验/close；
// 同时仍能发现库文件被外部删除、替换或截断并自愈。测试直接构造的 repo
// 默认用完即关，避免 Windows 上临时目录被长连接占住。
var reuseSQLiteConn atomic.Bool

func (r *sqliteRepo) open() error {
	r.opMu.Lock()
	defer r.opMu.Unlock()
	return r.openLocked()
}

// closeAfterOpLocked 供每次操作结束时调用：仅非复用模式立即关闭连接。
func (r *sqliteRepo) closeAfterOpLocked() error {
	if r.reuseConn {
		return nil
	}
	return r.closeLocked()
}

// connFileCurrent 判断复用连接对应的库文件是否仍是同一个文件且非空。
// 外部删除/替换/截断后必须丢弃旧句柄，按原路径重新打开并跑 schema 自愈。
func (r *sqliteRepo) connFileCurrent() bool {
	if r.fileID == nil {
		return false
	}
	st, err := os.Stat(r.path)
	if err != nil || st.Size() == 0 {
		return false
	}
	return os.SameFile(st, r.fileID)
}

func (r *sqliteRepo) rememberFileIDLocked() {
	if st, err := os.Stat(r.path); err == nil {
		r.fileID = st
		r.knownFileID = st
		r.initialized = true
		return
	}
	r.fileID = nil
}

// rememberKnownFile 在打开前记录上次库文件身份；发现当前文件消失、为空或
// 换成了另一个文件时标记需要整库重写，避免按旧快照做差分只写出一行。
func (r *sqliteRepo) rememberKnownFile() {
	if !r.initialized {
		return
	}
	if r.knownFileID == nil {
		r.needsFullSave = true
		return
	}
	st, err := os.Stat(r.path)
	if err != nil || st.Size() == 0 || !os.SameFile(st, r.knownFileID) {
		r.needsFullSave = true
	}
}

func (r *sqliteRepo) Close() error {
	r.opMu.Lock()
	defer r.opMu.Unlock()
	return r.closeLocked()
}

// closeLocked 要求调用方已持有 opMu。
func (r *sqliteRepo) closeLocked() error {
	if r.db == nil {
		return nil
	}
	err := r.db.Close()
	r.db = nil
	r.fileID = nil
	return err
}

// openLocked 要求调用方已持有 opMu。
func (r *sqliteRepo) openLocked() error {
	if r.db != nil {
		if !r.reuseConn {
			return nil
		}
		if r.ready.Load() && r.connFileCurrent() {
			// 复用连接也必须复核版本上限：库文件可能被更新版本的程序原地升级；
			// 发现版本过新立即关闭并清掉就绪标记，后续所有读写继续失败关闭。
			ver, verr := querySchemaVersion(r.db)
			if verr != nil {
				return verr
			}
			if ver > sqliteSchemaVersion {
				_ = r.closeLocked()
				r.ready.Store(false)
				r.ftsState.Store(0)
				r.pageCache.reset()
				return schemaTooNewError(ver)
			}
			return nil
		}
		// 复用连接发现库文件被删/替换/截断：关闭旧句柄重建 schema，并清掉分页缓存
		// （外部替换可能未推进 DataVersion/writeRev，否则会短暂返回旧库计数）。
		_ = r.closeLocked()
		r.ready.Store(false)
		r.ftsState.Store(0)
		r.pageCache.reset()
	}
	// 不在 open 里创建目录：数据目录由 InitPaths 负责，这里若顺手建目录，
	// 「父目录不可写」会变成静默成功，写盘失败反而测不出来。
	r.rememberKnownFile()
	db, err := sql.Open("sqlite", r.path)
	if err != nil {
		return err
	}
	// 连接池限制为 1 可以彻底避免 SQLITE_BUSY；dbMu 已保证写互斥。
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	// busy_timeout / synchronous 是连接级设置，每次打开都要设；
	// WAL 是库级持久属性、建表也只需一次，放进 ready 标记里跳过。
	for _, pragma := range []string{
		"PRAGMA busy_timeout=5000",
		"PRAGMA synchronous=NORMAL",
	} {
		if _, err := db.Exec(pragma); err != nil {
			_ = db.Close()
			return err
		}
	}
	// 版本检查必须发生在 ready 复用判断、WAL 切换和 ensureSchema 之前：
	// 更新版本的库可能含旧程序不认识的表/列/触发器，旧程序降级写入会破坏数据。
	ver, err := querySchemaVersion(db)
	if err != nil {
		_ = db.Close()
		return err
	}
	if ver > sqliteSchemaVersion {
		_ = db.Close()
		r.ready.Store(false)
		r.ftsState.Store(0)
		r.pageCache.reset()
		return schemaTooNewError(ver)
	}
	// ready 只是一份进程内缓存，磁盘上的库文件可能被外部删除、截断或替换。
	// 每次重新打开都先用一条只读查询核对 schema 版本与核心对象是否完整；一旦
	// 不匹配就重新执行 WAL/建表/迁移，避免后续写入永久报 no such table。
	if r.ready.Load() && r.schemaUsable(db) {
		r.db = db
		r.rememberFileIDLocked()
		return nil
	}
	if r.initialized {
		// 库文件还在但 schema 被破坏（截断/替换成旧库/空 schema），重建后同样
		// 不能按旧内存快照做差分。
		r.needsFullSave = true
	}
	r.ready.Store(false)
	r.ftsState.Store(0)
	if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		_ = db.Close()
		return err
	}
	r.db = db
	if err := r.ensureSchema(); err != nil {
		r.db = nil
		r.fileID = nil
		_ = db.Close()
		// 保留底层错误链，Load 才能用 sqliteIsCorrupt 区分格式损坏与权限/IO。
		return fmt.Errorf("%w: %w", ErrRepoReadFail, err)
	}
	r.ready.Store(true)
	r.pageCache.reset()
	r.rememberFileIDLocked()
	return nil
}

func querySchemaVersion(db *sql.DB) (int, error) {
	var ver int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil {
		return 0, err
	}
	return ver, nil
}

func schemaTooNewError(ver int) error {
	return fmt.Errorf("%w: 数据库 schema 为 v%d，当前程序最高支持 v%d，请升级 MusicLibDoc 后再打开该数据目录",
		ErrSchemaTooNew, ver, sqliteSchemaVersion)
}

// schemaUsable 判断当前打开的数据库是否已经完成本版本初始化。
// 只读检查，不修改数据库；缺表、缺列、缺索引、旧版 FTS 触发器或版本不匹配
// 都返回 false，由调用方重跑 WAL/ensureSchema 修复。极简环境没有 FTS5 时
// 表与触发器同时不存在属于合法的 LIKE 回退状态，不能误判为需要重建。
func (r *sqliteRepo) schemaUsable(db *sql.DB) bool {
	ver, err := querySchemaVersion(db)
	if err != nil {
		return false
	}
	if ver != sqliteSchemaVersion {
		return false
	}
	if !sqliteHasObjects(db, "table", []string{
		"tracks", "albums", "album_meta", "meta", "scan_checkpoint", "scan_checkpoint_tracks",
	}) {
		return false
	}
	requiredCols := make([]string, 0, len(trackColumns)+1)
	for _, col := range trackColumns {
		requiredCols = append(requiredCols, col.name)
	}
	// album_dir_norm 是 VIRTUAL 生成列，PRAGMA table_info 看不到，必须查 table_xinfo。
	requiredCols = append(requiredCols, "album_dir_norm")
	if !tracksHaveColumns(db, requiredCols) {
		return false
	}
	if !sqliteHasObjects(db, "index", []string{
		"idx_tracks_album_id",
		"idx_tracks_album_artist",
		"idx_tracks_artist",
		"idx_tracks_artist_id",
		"idx_tracks_path",
		"idx_tracks_lrc_path",
		"idx_tracks_title",
		"idx_tracks_mtime",
		"idx_tracks_lossless",
		"idx_tracks_search_norm_null",
		"idx_tracks_search_public_norm_null",
		"idx_tracks_dir_norm",
		"idx_tracks_order",
	}) {
		return false
	}
	hasTable, triggers, auCurrent, err := querySearchFTSState(db)
	if err != nil {
		return false
	}
	if !hasTable && triggers == 0 {
		return true
	}
	return hasTable && triggers == 3 && auCurrent
}

func sqliteHasObjects(db *sql.DB, typ string, required []string) bool {
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type=?`, typ)
	if err != nil {
		return false
	}
	defer rows.Close()
	have := make([]string, 0, len(required)+4)
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return false
		}
		have = append(have, name)
	}
	if err := rows.Err(); err != nil {
		return false
	}
	return namesContainAll(have, required)
}

func tracksHaveColumns(db *sql.DB, required []string) bool {
	rows, err := db.Query(`SELECT name FROM pragma_table_xinfo('tracks')`)
	if err != nil {
		return false
	}
	defer rows.Close()
	have := make([]string, 0, len(required))
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return false
		}
		have = append(have, name)
	}
	if err := rows.Err(); err != nil {
		return false
	}
	return namesContainAll(have, required)
}

func namesContainAll(have, required []string) bool {
	for _, want := range required {
		found := false
		for _, got := range have {
			if got == want {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
