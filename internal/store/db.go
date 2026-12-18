package store

// 曲库共享状态：所有读写都经由 dbRead/dbWrite，避免 map 并发访问。

import (
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

var currentDB core.Obj

// dataVersion 记录曲库被成功改写的次数。/api/library 的聚合视图缓存用它判断
// 数据是否变化：没变就一直复用缓存，不再每 10 秒无条件重建（重建时新旧两份
// 曲库视图同时驻留，还会触发一轮 GC）。所有写库入口统一在这里递增。
var dataVersion atomic.Uint64

// DataVersion 返回曲库数据版本号，供派生缓存判断是否需要失效。
func DataVersion() uint64 { return dataVersion.Load() }

// 曲库是全进程共享的一张 map，最多 3 个任务并发 + HTTP 请求同时在读。
// Go 的 map 并发读写会直接 fatal（不是 recover 能兜住的 panic），所以所有
// 读写都经过下面两把锁：读用 dbRead（回调里别持有节点引用），写用 dbWrite。
var dbMu sync.RWMutex

// ---------------- 数据访问 ----------------

func LoadDBShared() core.Obj {
	dbMu.Lock()
	defer dbMu.Unlock()
	if currentDB == nil {
		currentDB = loadDB()
	}
	return currentDB
}

// ensureDBLocked 必须在持有 dbMu 写锁时调用。
func ensureDBLocked() core.Obj {
	if currentDB == nil {
		currentDB = loadDB()
	}
	return currentDB
}

// dbRead 在读锁内访问曲库；回调里必须只用完即走，不能把 db 或其子 map 留到外面。
func DbRead(fn func(db core.Obj)) {
	dbMu.RLock()
	if currentDB == nil {
		dbMu.RUnlock()
		dbMu.Lock()
		_ = ensureDBLocked()
		dbMu.Unlock()
		dbMu.RLock()
	}
	db := currentDB
	defer dbMu.RUnlock()
	fn(db)
}

// cloneDBValue 深拷贝曲库中的可变容器。曲库记录里混着 Obj、[]interface{}、
// []Obj、[]string 等类型，写盘失败时必须在内存里恢复成写前状态，不能只拷顶层 map。
func cloneDBValue(v interface{}) interface{} {
	switch x := v.(type) {
	case core.Obj:
		out := make(core.Obj, len(x))
		for k, item := range x {
			out[k] = cloneDBValue(item)
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, item := range x {
			out[i] = cloneDBValue(item)
		}
		return out
	case []core.Obj:
		out := make([]core.Obj, len(x))
		for i, item := range x {
			out[i] = cloneDBValue(item).(core.Obj)
		}
		return out
	case []string:
		out := make([]string, len(x))
		copy(out, x)
		return out
	case map[string]string:
		out := make(map[string]string, len(x))
		for k, item := range x {
			out[k] = item
		}
		return out
	default:
		return v
	}
}

func cloneDB(db core.Obj) core.Obj {
	if db == nil {
		return nil
	}
	return cloneDBValue(db).(core.Obj)
}

// dbWrite 在写锁内改曲库并落盘，返回落盘错误。后台任务可以忽略返回值（store
// 层已记日志），但 HTTP 写接口必须把它返回给用户，不能出现「页面显示已保存、
// 重启后数据丢失」。曲库处于损坏保护状态时直接拒绝，既不修改内存也不落盘。
//
// 写入采用「改副本 → 落盘 → 成功后再替换」：以前直接改 currentDB，落盘失败
// 时内存已经变了、磁盘还是旧的，后续一次成功写库会把这次报错的改动一起带进
// 磁盘，调用方还会把缓存刷新成“已保存”的假状态。
func writableDBLocked() (core.Obj, error) {
	db := ensureDBLocked()
	if dbCorrupt.Load() {
		Logf("ERROR", "Library file is in corruption-protection mode; write refused. Run a full scan to recover")
		return nil, fmt.Errorf("曲库处于损坏保护状态，未写盘")
	}
	if v, ok := db["tracks"]; ok {
		if _, good := v.(core.Obj); !good {
			Logf("ERROR", "Library tracks field has an invalid structure; write refused (to avoid silently writing an empty map)")
			return nil, fmt.Errorf("曲库 tracks 字段结构异常，未写盘")
		}
	}
	return db, nil
}

// DbChange 在写锁内按显式变更集落盘：回调只读 db 并往 ch 里登记新增/更新/
// 删除的行，不再整库克隆后做 diffDB。回调禁止修改 db 里的任何 map。
// 落盘成功后才把变更应用到内存曲库；失败时内存保持原样。
func DbChange(fn func(db core.Obj, ch *Change)) error {
	dbMu.Lock()
	defer dbMu.Unlock()
	if _, err := writableDBLocked(); err != nil {
		return err
	}
	ch := newChange()
	fn(currentDB, ch)
	if ch.Empty() {
		return nil
	}
	if err := saveChangeLocked(ch); err != nil {
		Logf("ERROR", "Failed to write the library: "+err.Error())
		return core.NewDetailError("db_save_failed", err, core.Obj{"detail": err.Error()})
	}
	dataVersion.Add(1)
	return nil
}

func DbWrite(fn func(db core.Obj)) error {
	dbMu.Lock()
	defer dbMu.Unlock()
	db, err := writableDBLocked()
	if err != nil {
		return err
	}
	next := cloneDB(db)
	// 补 tracks 必须补在副本上，不能先改 currentDB：否则后续落盘失败时，
	// 内存里已经被塞进一个空 tracks，和注释承诺的“写盘失败保持旧库”不一致。
	if _, ok := next["tracks"]; !ok {
		next["tracks"] = core.Obj{}
	}
	fn(next)
	if err := saveDBUnlocked(db, next); err != nil {
		Logf("ERROR", "Failed to write the library: "+err.Error())
		return core.NewDetailError("db_save_failed", err, core.Obj{"detail": err.Error()})
	}
	currentDB = next
	dataVersion.Add(1)
	return nil
}

// UpdateTracksChange 是 UpdateTracks 的显式变更版本：回调只读 tracks 并用 ch
// 登记替换/删除的曲目，落盘只写这些行，不再遍历全库做差异比较。
func UpdateTracksChange(fn func(tracks core.Obj, ch *Change)) error {
	return DbChange(func(db core.Obj, ch *Change) {
		fn(DbTracks(db), ch)
	})
}

// UpdateTracks 只替换 tracks 一张表，供逐首保存使用。dbWrite 会深拷贝整库，
// 6000 首批量保存时每首复制一遍所有曲目字段，CPU/内存放大明显；这里只浅拷贝
// 顶层 map 和 tracks map，未修改的曲目记录仍共享只读，落盘失败时 currentDB
// 不会被改动。fn 只能增删/替换 tracks 里的条目，不能原地修改已有记录。
func UpdateTracks(fn func(tracks core.Obj)) error {
	dbMu.Lock()
	defer dbMu.Unlock()
	db := ensureDBLocked()
	if dbCorrupt.Load() {
		Logf("ERROR", "Library file is in corruption-protection mode; write refused. Run a full scan to recover")
		return core.NewDetailError("db_corrupt", fmt.Errorf("曲库处于损坏保护状态，未写盘"), nil)
	}
	tracks, ok := db["tracks"].(core.Obj)
	if !ok {
		if _, exists := db["tracks"]; exists {
			Logf("ERROR", "Library tracks field has an invalid structure; write refused (to avoid silently writing an empty map)")
			return core.NewDetailError("db_tracks_invalid", fmt.Errorf("曲库 tracks 字段结构异常，未写盘"), nil)
		}
		tracks = core.Obj{}
	}
	nextTracks := make(core.Obj, len(tracks)+1)
	for k, v := range tracks {
		nextTracks[k] = v
	}
	fn(nextTracks)
	next := make(core.Obj, len(db)+1)
	for k, v := range db {
		next[k] = v
	}
	next["tracks"] = nextTracks
	if err := saveDBUnlocked(db, next); err != nil {
		Logf("ERROR", "Failed to write the library: "+err.Error())
		return core.NewDetailError("db_save_failed", err, core.Obj{"detail": err.Error()})
	}
	currentDB = next
	dataVersion.Add(1)
	return nil
}

// ReplaceDBWithMerge 在锁内先让 merge 合并当前曲库中扫描期间产生的手工修改，
// 再落盘并替换。merge 必须只写 next，不能把 cur 的 map 留到锁外。
// 损坏保护下只允许用户显式完整扫描通过 ReplaceDBWithMergeForFullScan 恢复。
func ReplaceDBWithMerge(db core.Obj, merge func(cur, next core.Obj)) error {
	return replaceDBWithMerge(db, merge, false)
}

// ReplaceDBWithMergeForFullScan 是用户显式完整扫描的恢复入口。
// 自动流程必须调用 ReplaceDBWithMerge，即使其本次使用完整扫描也不能自动解除保护。
func ReplaceDBWithMergeForFullScan(db core.Obj, merge func(cur, next core.Obj)) error {
	return replaceDBWithMerge(db, merge, true)
}

func validateReplaceInput(db core.Obj, allowCorruptRecovery bool) error {
	if db == nil {
		return fmt.Errorf("新曲库为空，拒绝替换")
	}
	if _, ok := db["tracks"].(core.Obj); !ok {
		return fmt.Errorf("新曲库 tracks 字段结构异常，拒绝替换")
	}
	if dbCorrupt.Load() && !allowCorruptRecovery {
		return fmt.Errorf("曲库文件损坏，请先重新执行完整扫描后再保存")
	}
	return nil
}

func replaceDBWithMerge(db core.Obj, merge func(cur, next core.Obj), allowCorruptRecovery bool) error {
	dbMu.Lock()
	defer dbMu.Unlock()
	if err := validateReplaceInput(db, allowCorruptRecovery); err != nil {
		return err
	}
	// merge 传入的是活 map 时，任何「顺手写 cur」的实现都会污染当前内存曲库；
	// 落盘后再深拷贝一份，调用方之后改自己的 db 也不会改到内存里的库。
	if merge != nil && currentDB != nil {
		merge(cloneDB(currentDB), db)
	}
	if err := saveDBUnlocked(currentDB, db); err != nil {
		return err
	}
	currentDB = cloneDB(db)
	if allowCorruptRecovery {
		dbCorrupt.Store(false)
	}
	dataVersion.Add(1)
	return nil
}

// ReplaceDBWithMergeChange 与 ReplaceDBWithMerge 相同的合并语义，但合并回调
// 直接往 ch 里登记变更行：不克隆整库、不做 diffDB，SQLite 只写变化行。
// 回调可以读 cur 与改写 next，但禁止修改 cur 里的任何 map。
func ReplaceDBWithMergeChange(db core.Obj, merge func(cur, next core.Obj, ch *Change)) error {
	return replaceDBWithMergeChange(db, merge, false)
}

// ReplaceDBWithMergeForFullScanChange 是显式完整扫描的显式变更集版本。
func ReplaceDBWithMergeForFullScanChange(db core.Obj, merge func(cur, next core.Obj, ch *Change)) error {
	return replaceDBWithMergeChange(db, merge, true)
}

func replaceDBWithMergeChange(db core.Obj, merge func(cur, next core.Obj, ch *Change), allowCorruptRecovery bool) error {
	dbMu.Lock()
	defer dbMu.Unlock()
	if err := validateReplaceInput(db, allowCorruptRecovery); err != nil {
		return err
	}
	cur := currentDB
	if cur == nil {
		cur = ensureDBLocked()
	}
	ch := newChange()
	if merge != nil {
		merge(cur, db, ch)
	}
	// 损坏保护下的完整扫描是恢复入口：此时内存曲库可能结构异常或与磁盘不一致，
	// 显式增量无法保证清掉残留行，必须走一次整库替换，不能只写 ch 里的变化行。
	if dbCorrupt.Load() && allowCorruptRecovery {
		if err := saveDBUnlocked(cur, db); err != nil {
			return err
		}
		currentDB = cloneDB(db)
		dbCorrupt.Store(false)
		dataVersion.Add(1)
		return nil
	}
	if ch.Empty() {
		if allowCorruptRecovery {
			dbCorrupt.Store(false)
		}
		return nil
	}
	if err := saveChangeLocked(ch); err != nil {
		return err
	}
	if allowCorruptRecovery {
		dbCorrupt.Store(false)
	}
	dataVersion.Add(1)
	return nil
}
