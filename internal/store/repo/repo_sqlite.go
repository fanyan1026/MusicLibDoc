package repo

// SQLite 实现：tracks 表把常用查询字段拆成规范化列并建索引，其余字段放
// extra_json；albums/album_meta 保存明细 JSON，meta 保存顶层状态。写入只落
// 变化行，旧版 docs 表只在 schema v2 升级时读取一次，保留作回滚依据。

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	sqlite "modernc.org/sqlite" // 纯 Go 驱动，无 cgo，amd64/arm64 都能交叉编译

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

const (
	sqlUpsertMeta = `INSERT INTO meta(k,v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`
	sqlDelMeta    = `DELETE FROM meta WHERE k=?`
)

type sqliteRepo struct {
	jsonPath string // 迁移来源：data/tracks.json
	path     string // data/tracks.sqlite
	db       *sql.DB
	ready    atomic.Bool // WAL 与建表只在首次打开时做
	// opMu 串行化同一个 sqliteRepo 的全部数据库操作。
	// 上层 dbMu 通常已经串行，但 repo 也会被测试/预检直接调用；把连接生命周期
	// 锁在操作内部，避免并发 open/Close 读写 r.db、r.ready 造成竞态或误关连接。
	opMu sync.Mutex
	// skipWarnAt 限制「分页跳过损坏行」WARN 日志频率，避免翻页刷屏。
	skipWarnAt atomic.Int64
	// loadSkipped 记录最近一次 Load 因单行损坏而跳过的条数（受 opMu 保护）。
	// 全量重写会清空四张表，这些被跳过的行若被静默覆盖就永久丢失，必须先拒绝。
	loadSkipped int
	// ftsState 缓存曲库检索 FTS 索引是否可用（0 未探测 / 1 可用 / 2 回退 LIKE）。
	// 连接每次用完即关，但 FTS 表与触发器持久化在库文件里，进程内只需探测一次。
	ftsState atomic.Int32
	// writeRev 记录绕过 DbChange 的仓库直接写入（含测试 Save），分页缓存据此失效。
	writeRev atomic.Uint64
	// reuseConn 让长期运行的服务进程复用 SQLite 连接；测试直接构造的临时 repo
	// 默认 false（用完即关，避免 Windows 临时目录清理时文件仍被占用）。
	// 连接与 fileID 都受 opMu 保护。
	reuseConn bool
	fileID    os.FileInfo
	// knownFileID 跨 Close 保留最近一次成功打开的库文件身份，用来发现运行期
	// 外部删除/截断/替换；needsFullSave 在发现后保持到下一次整库重写成功。
	initialized   bool
	knownFileID   os.FileInfo
	needsFullSave bool
	pageCache     pageResultCache
}

// EnableConnectionReuse 开启 SQLite 连接复用。只在进程启动装配时调用；
// 测试里不开启，避免临时目录在清理时仍被长连接占用。
func EnableConnectionReuse() { reuseSQLiteConn.Store(true) }

func (r *sqliteRepo) Name() string { return "sqlite" }

// open / openLocked / Close 的连接复用实现见 repo.go。

// emptyWithPendingJSONLocked 判断当前已打开的 SQLite 是否为空库且旧 tracks.json
// 尚未迁移（调用方已持有 opMu/r.db）。只在三条数据表都为空时返回 true，
// 已迁移过但改名失败的情况 rows>0 不受影响；迁移标记存在时即使曲库后来被
// 用户主动清空，也不再拿残留的 tracks.json 复活旧曲库。
func (r *sqliteRepo) emptyWithPendingJSONLocked() bool {
	if _, err := os.Stat(r.jsonPath); err != nil {
		return false
	}
	var marker int
	if err := r.db.QueryRow(`SELECT 1 FROM meta WHERE k=?`, metaKeyMigratedFromJSON).Scan(&marker); err == nil {
		return false
	}
	var docs int
	if err := r.db.QueryRow(`SELECT
		(SELECT COUNT(*) FROM tracks) +
		(SELECT COUNT(*) FROM albums) +
		(SELECT COUNT(*) FROM album_meta)`).Scan(&docs); err != nil {
		return false
	}
	return docs == 0
}

// prepareQueryReady 为分页查询做首次就绪：SQLite 不存在时先从 JSON 迁移，
// 不再只建一个空 schema；已经存在但为空且 JSON 仍在时同样补迁移。
// 调用方不能持有 opMu；复用连接时保留连接，否则按旧语义关闭。
func (r *sqliteRepo) prepareQueryReady() error {
	r.opMu.Lock()
	defer r.opMu.Unlock()
	if r.ready.Load() {
		if _, err := os.Stat(r.path); err == nil {
			return nil
		}
	}
	if _, err := os.Stat(r.path); os.IsNotExist(err) {
		if _, jerr := os.Stat(r.jsonPath); jerr == nil {
			_, merr := r.migrateFromJSON()
			return merr
		}
	}
	if err := r.openLocked(); err != nil {
		return err
	}
	if r.emptyWithPendingJSONLocked() {
		_ = r.closeLocked()
		r.ready.Store(false)
		_, merr := r.migrateFromJSON()
		return merr
	}
	return r.closeAfterOpLocked()
}

func (r *sqliteRepo) Load() (*model.Library, error) {
	started := time.Now()
	lib, err := r.load()
	sqliteStats.load.record(started, err)
	return lib, err
}

// loadOpenFailure 区分库文件真损坏与可恢复的打开失败：只有格式损坏才交给
// 上层改名留档，其余按读取失败返回（失败关闭但不搬文件）。
func (r *sqliteRepo) loadOpenFailure(err error) (*model.Library, error) {
	if errors.Is(err, ErrSchemaTooNew) {
		return nil, err
	}
	_, serr := os.Stat(r.path)
	switch {
	case serr == nil:
		if sqliteIsCorrupt(err) {
			return nil, fmt.Errorf("%w: %v", ErrRepoCorrupt, err)
		}
		return nil, fmt.Errorf("%w: %v", ErrRepoReadFail, err)
	case errors.Is(serr, os.ErrNotExist):
		// 文件确实不存在（从未建库或整库被移走）：退回 JSON 至少能启动。
		return activateJSONFallback(r.jsonPath).Load()
	default:
		return nil, fmt.Errorf("%w: 无法确认库文件状态：%v", ErrRepoReadFail, serr)
	}
}

func (r *sqliteRepo) load() (*model.Library, error) {
	r.opMu.Lock()
	defer r.opMu.Unlock()
	r.loadSkipped = 0
	if _, err := os.Stat(r.path); os.IsNotExist(err) {
		// SQLite 库还不存在：有旧 JSON 就先迁移，否则算首次启动。
		if _, jerr := os.Stat(r.jsonPath); jerr == nil {
			return r.migrateFromJSON()
		}
		return nil, ErrRepoNotExist
	}
	if err := r.openLocked(); err != nil {
		return r.loadOpenFailure(err)
	}
	// 库文件存在但一条记录都没有、旧 tracks.json 仍在：说明先前只建了空库
	// 却没执行迁移，此时读空库会让旧曲库在界面上「消失」。先补一次迁移。
	if r.emptyWithPendingJSONLocked() {
		_ = r.closeLocked()
		r.ready.Store(false)
		return r.migrateFromJSON()
	}
	// 用完即关：曲库操作频率很低（启动读一次、保存时写一次），
	// 长期持有连接会在 Windows 上锁住文件（测试删临时目录、用户换存储都会踩到）。
	defer r.closeAfterOpLocked()

	lib := &model.Library{Extra: map[string]any{}}
	tracks, err := r.loadTrackRows()
	if err != nil {
		return nil, err
	}
	lib.Tracks = tracks
	albums, err := r.loadJSONTable("albums", `SELECT k,json FROM albums`)
	if err != nil {
		return nil, err
	}
	lib.Albums = albums
	albumMeta, err := r.loadJSONTable("album_meta", `SELECT k,json FROM album_meta`)
	if err != nil {
		return nil, err
	}
	lib.AlbumMeta = albumMeta
	if err := r.loadLibraryMetaRows(lib); err != nil {
		return nil, err
	}
	return lib, nil
}

// loadLibraryMetaRows 读取 meta 表的 stats/orphans/updated/rev 与扩展键；
// 单条 JSON 坏掉时只跳过该条，不让整库读不出来。
func (r *sqliteRepo) loadLibraryMetaRows(lib *model.Library) error {
	mrows, err := r.db.Query(`SELECT k,v FROM meta`)
	if err != nil {
		return sqliteReadError(err)
	}
	defer mrows.Close()
	for mrows.Next() {
		var k, v string
		if err := mrows.Scan(&k, &v); err != nil {
			return sqliteReadError(err)
		}
		var val interface{}
		if err := json.Unmarshal([]byte(v), &val); err != nil {
			r.loadSkipped++
			continue // 单个 meta 坏掉不该让整库读不出来
		}
		switch k {
		case "stats":
			if m, ok := val.(map[string]any); ok {
				lib.Stats = core.CopyObj(m)
			} else {
				lib.Extra[k] = val
			}
		case "orphans":
			lib.Orphans = model.OrphansFromAny(val)
		case "updated":
			lib.Updated = int64(core.NumOr(val, 0))
		case "rev":
			lib.Rev = int64(core.NumOr(val, 0))
		case metaKeyMigratedFromJSON:
			// 内部迁移标记只供 SQLite 仓库判断，不暴露进曲库 Extra。
		default:
			lib.Extra[k] = val
		}
	}
	if err := mrows.Err(); err != nil {
		return sqliteReadError(err)
	}
	return nil
}

// migrateFromJSON 把旧单文件曲库一次性导入 SQLite（调用方已持有 opMu）。
// 成功后才把 tracks.json 改名留档（内容原样保留，不删除），失败则回滚。
func (r *sqliteRepo) migrateFromJSON() (*model.Library, error) {
	b, err := os.ReadFile(r.jsonPath) // #nosec G304 -- 固定私有数据目录下的曲库路径
	if os.IsNotExist(err) {
		return nil, ErrRepoNotExist
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRepoReadFail, err)
	}
	db, perr := parseDBBytes(b)
	if perr != nil {
		return nil, perr // ErrRepoCorrupt：交给上层改名留档，不迁移坏数据
	}
	if err := r.openLocked(); err != nil {
		if errors.Is(err, ErrSchemaTooNew) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %v", ErrRepoReadFail, err)
	}
	defer r.closeAfterOpLocked()
	if err := r.saveAllWithMeta(db, map[string]string{metaKeyMigratedFromJSON: "1"}); err != nil {
		_ = r.closeLocked()
		r.ready.Store(false)
		r.removeFailedMigrationFiles()
		return nil, fmt.Errorf("%w: 迁移写入失败: %v", ErrRepoReadFail, err)
	}
	// 条数对不上说明迁移中途丢了数据，宁可退回 JSON 也不接受半份库。
	if got, cerr := r.countDocs(); cerr != nil || got != countDBRows(db) {
		_ = r.closeLocked()
		r.ready.Store(false)
		r.removeFailedMigrationFiles()
		return nil, fmt.Errorf("%w: 迁移校验失败(期望 %d 行, got  %d)", ErrRepoReadFail, countDBRows(db), got)
	}
	bak := fmt.Sprintf("%s.migrated-%d", r.jsonPath, time.Now().Unix())
	if rerr := atomicfs.RenameRetry(r.jsonPath, bak); rerr != nil {
		logf("WARN", "Library migration completed, but renaming the old file failed (migration will be skipped next start): "+rerr.Error())
	} else {
		logf("INFO", "Library migrated from JSON to SQLite; old file kept as "+filepath.Base(bak))
	}
	return db, nil
}

func (r *sqliteRepo) countDocs() (int, error) {
	var n int
	err := r.db.QueryRow(`SELECT
		(SELECT COUNT(*) FROM tracks) +
		(SELECT COUNT(*) FROM albums) +
		(SELECT COUNT(*) FROM album_meta)`).Scan(&n)
	return n, err
}

func countDBRows(lib *model.Library) int {
	if lib == nil {
		return 0
	}
	// 与 saveAll 口径一致：typed 快照里每个键都会落一行（非对象条目在
	// LibraryFromObj 已归一为空记录），这里直接按条数统计。
	return len(lib.Tracks) + len(lib.Albums) + len(lib.AlbumMeta)
}

func (r *sqliteRepo) Save(prev, next *model.Library) error {
	started := time.Now()
	err := r.save(prev, next)
	sqliteStats.save.record(started, err)
	return err
}

func (r *sqliteRepo) save(prev, next *model.Library) error {
	r.opMu.Lock()
	defer r.opMu.Unlock()
	if err := r.openLocked(); err != nil {
		return err
	}
	defer r.closeAfterOpLocked()
	if prev == nil || r.needsFullSave {
		err := r.saveAll(next)
		if err == nil {
			r.needsFullSave = false
		}
		return err
	}
	ch := diffDB(prev, next)
	if ch.Empty() {
		return nil
	}

	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // 已 Commit 时是空操作

	if err := saveChangeRows(tx, ch); err != nil {
		return err
	}
	for k, v := range ch.MetaSet {
		b, merr := json.Marshal(v)
		if merr != nil {
			return merr
		}
		if _, err := tx.Exec(sqlUpsertMeta, k, string(b)); err != nil {
			return err
		}
	}
	for _, k := range ch.MetaDel {
		if _, err := tx.Exec(sqlDelMeta, k); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	r.writeRev.Add(1)
	return nil
}

// SaveChange 直接按显式变更集写入变化的行；SQLite 模式不再调用 diffDB。
// 第一个参数是接口要求的整库快照，SQLite 按行写，用不到，故用 _ 占位。
func saveChangeRows(tx *sql.Tx, ch *Change) error {
	for id, rec := range ch.Tracks {
		if rec == nil {
			if err := deleteRepoRecord(tx, "tracks", id); err != nil {
				return err
			}
			continue
		}
		if err := upsertRepoRecord(tx, "tracks", id, codec.Obj(rec, true)); err != nil {
			return err
		}
	}
	for _, kind := range []string{"albums", "album_meta"} {
		for id, rec := range albumChangeMap(ch, kind) {
			if rec == nil {
				if err := deleteRepoRecord(tx, kind, id); err != nil {
					return err
				}
				continue
			}
			if err := upsertRepoRecord(tx, kind, id, codec.Obj(rec)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *sqliteRepo) SaveChange(base *model.Library, ch *Change) error {
	started := time.Now()
	err := r.saveChange(base, ch)
	sqliteStats.saveChange.record(started, err)
	return err
}

func (r *sqliteRepo) saveChange(_ *model.Library, ch *Change) error {
	r.opMu.Lock()
	defer r.opMu.Unlock()
	if err := r.openLocked(); err != nil {
		return err
	}
	defer r.closeAfterOpLocked()
	if ch == nil || ch.Empty() {
		return nil
	}
	if r.needsFullSave {
		return ErrRepoReplaced
	}
	if r.loadSkipped > 0 {
		for kind := range ch.DropTables {
			if isTableKey(kind) {
				return fmt.Errorf("曲库加载时有 %d 条损坏记录被跳过，已拒绝清空数据表以免永久丢失；请先备份 data/tracks.sqlite 并修复损坏记录后重启再试", r.loadSkipped)
			}
		}
	}
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for kind := range ch.DropTables {
		if !isTableKey(kind) {
			continue
		}
		if _, err := tx.Exec(tableDeleteSQL(kind)); err != nil {
			return err
		}
	}
	if err := saveChangeRows(tx, ch); err != nil {
		return err
	}
	for k, v := range ch.MetaSet {
		b, merr := json.Marshal(v)
		if merr != nil {
			return merr
		}
		if _, err := tx.Exec(sqlUpsertMeta, k, string(b)); err != nil {
			return err
		}
	}
	for _, k := range ch.MetaDel {
		if _, err := tx.Exec(sqlDelMeta, k); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	r.writeRev.Add(1)
	return nil
}

// 内部 meta 键：JSON 已迁移到 SQLite 的持久标记。即使曲库后来被清空、
// 且旧的 tracks.json 因改名失败留在原地，也不再自动补迁移把旧曲库导回来。
const metaKeyMigratedFromJSON = "migrated_from_json"

// saveAll 用于全库替换（扫描结果整体落库）：清空后一次写完，仍然是一个事务。
func (r *sqliteRepo) saveAll(lib *model.Library) error {
	return r.saveAllWithMeta(lib, nil)
}

// saveAllWithMeta 与 saveAll 相同，并在同一事务内额外写入/保留内部 meta 标记。
func (r *sqliteRepo) saveAllWithMeta(lib *model.Library, extraMeta map[string]string) error {
	if lib == nil {
		return fmt.Errorf("新曲库为空，拒绝保存")
	}
	if n := r.loadSkipped; n > 0 {
		return fmt.Errorf("曲库加载时有 %d 条损坏记录被跳过，已拒绝全量重写以免永久丢失；请先备份 data/tracks.sqlite 并修复损坏记录后重启再试", n)
	}
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	keptMarker := ""
	if _, override := extraMeta[metaKeyMigratedFromJSON]; !override {
		_ = tx.QueryRow(`SELECT v FROM meta WHERE k=?`, metaKeyMigratedFromJSON).Scan(&keptMarker)
	}
	if _, err := tx.Exec(`DELETE FROM tracks`); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM albums`); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM album_meta`); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM meta`); err != nil {
		return err
	}
	if err := writeAllRows(tx, lib); err != nil {
		return err
	}
	if keptMarker != "" {
		if _, err := tx.Exec(sqlUpsertMeta, metaKeyMigratedFromJSON, keptMarker); err != nil {
			return err
		}
	}
	for k, v := range extraMeta {
		if _, err := tx.Exec(sqlUpsertMeta, k, v); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	r.writeRev.Add(1)
	return nil
}

// sqliteIsCorrupt 区分「数据库文件本身坏了」与「暂时打不开」。
// 只有 SQLITE_CORRUPT / SQLITE_NOTADB（以及等价的驱动报错文本）才允许
// 上层把文件改名留档；busy、permission、read-only、I/O 错误都必须保持原样，
// 等环境恢复后重试，否则一次锁冲突就把健康曲库搬走。
func sqliteIsCorrupt(err error) bool {
	var se *sqlite.Error
	if errors.As(err, &se) {
		switch se.Code() {
		case 11, 26, 267: // SQLITE_CORRUPT / SQLITE_NOTADB / SQLITE_CORRUPT_VTAB
			return true
		}
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "file is not a database") ||
		strings.Contains(msg, "database disk image is malformed")
}

// sqliteReadError 给打开成功后的查询/扫描错误定性：格式损坏返回 ErrRepoCorrupt
// （上层可备份留档），busy/权限/IO 等仍算 ErrRepoReadFail（原文件保留待重试）。
func sqliteReadError(err error) error {
	if err == nil {
		return nil
	}
	if sqliteIsCorrupt(err) {
		return fmt.Errorf("%w: %v", ErrRepoCorrupt, err)
	}
	return fmt.Errorf("%w: %v", ErrRepoReadFail, err)
}

// removeFailedMigrationFiles 清掉迁移失败时写了一半的库文件与 WAL 附属文件，
// 避免残留 -wal 在下次启动时被重放到新库。
func (r *sqliteRepo) removeFailedMigrationFiles() {
	_ = os.Remove(r.path)
	_ = os.Remove(r.path + "-wal")
	_ = os.Remove(r.path + "-shm")
}

func (r *sqliteRepo) BackupCorrupt() (string, error) {
	started := time.Now()
	bak, err := r.backupCorrupt()
	sqliteStats.backupCorrupt.record(started, err)
	return bak, err
}

func (r *sqliteRepo) backupCorrupt() (string, error) {
	_ = r.Close()
	// 迁移阶段损坏的是 JSON，SQLite 还没建起来，改名的应是 JSON 原文件。
	if _, err := os.Stat(r.path); os.IsNotExist(err) {
		if _, jerr := os.Stat(r.jsonPath); jerr == nil {
			bak := corruptBackupName(r.jsonPath)
			return bak, atomicfs.RenameRetry(r.jsonPath, bak)
		}
	}
	bak := corruptBackupName(r.path)
	moved, err := moveCorruptSidecars(r.path, bak)
	if err != nil {
		return "", err
	}
	if err := atomicfs.RenameRetry(r.path, bak); err != nil {
		restoreCorruptSidecars(r.path, bak, moved)
		return "", err
	}
	// 坏库已经移走，下一次打开会是全新的空库：必须重新做 WAL 与建表，
	// 否则 ready 还停在 true，新库没有表，保存时报 no such table。
	r.ready.Store(false)
	r.ftsState.Store(0)
	return bak, nil
}
