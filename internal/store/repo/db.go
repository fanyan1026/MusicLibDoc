package repo

// 曲库共享状态：所有读写都经由 DbRead / DbChange，避免并发访问。
// 内存里的整库快照是类型化的 *model.Library，map 形态只在 JSON/SQLite
// codec 边界出现一次。

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

var currentDB *model.Library

// dataVersion 记录曲库被成功改写的次数。/api/library 的聚合视图缓存用它判断
// 数据是否变化：没变就一直复用缓存，不再每 10 秒无条件重建（重建时新旧两份
// 曲库视图同时驻留，还会触发一轮 GC）。所有写库入口统一在这里递增。
var dataVersion atomic.Uint64

// DataVersion 返回曲库数据版本号，供派生缓存判断是否需要失效。
func DataVersion() uint64 { return dataVersion.Load() }

// 曲库是全进程共享的一份快照，最多 3 个任务并发 + HTTP 请求同时在读。
// Go 的 map 并发读写会直接 fatal（不是 recover 能兜住的 panic），所以所有
// 读写都经过下面两把锁：读用 DbRead（回调里别持有节点引用），写用 DbChange。
var dbMu sync.RWMutex

// ---------------- 数据访问 ----------------

// ensureDBLocked 必须在持有 dbMu 写锁时调用。
func ensureDBLocked() *model.Library {
	if currentDB == nil {
		currentDB = loadDB()
	}
	return currentDB
}

// DbRead 在读锁内访问曲库；回调里必须只用完即走，不能把 lib 或其子 map 留到外面。
func DbRead(fn func(lib *model.Library)) {
	dbMu.RLock()
	if currentDB == nil {
		dbMu.RUnlock()
		dbMu.Lock()
		_ = ensureDBLocked()
		dbMu.Unlock()
		dbMu.RLock()
	}
	lib := currentDB
	defer dbMu.RUnlock()
	fn(lib)
}

// writableDBLocked 取写锁内可写的整库快照。曲库处于损坏保护状态时直接拒绝，
// 既不修改内存也不落盘。落盘失败时内存保持原样。
func writableDBLocked() (*model.Library, error) {
	lib := ensureDBLocked()
	if dbCorrupt.Load() {
		logf("ERROR", "Library file is in corruption-protection mode; write refused. Run a full scan to recover")
		return nil, fmt.Errorf("曲库处于损坏保护状态，未写盘")
	}
	return lib, nil
}

// DbChange 在写锁内按显式变更集落盘：回调只读 lib 并往 ch 里登记新增/更新/
// 删除的行，不再整库克隆后做 diffDB。回调禁止修改 lib 里的任何 map。
// 落盘成功后才把变更应用到内存曲库；失败时内存保持原样。
//
// 写入采用「登记变更 → 落盘 → 成功后再应用」：以前直接改 currentDB，落盘失败
// 时内存已经变了、磁盘还是旧的，后续一次成功写库会把这次报错的改动一起带进
// 磁盘，调用方还会把缓存刷新成“已保存”的假状态。
func DbChange(fn func(lib *model.Library, ch *Change)) error {
	return dbChangeErr(func(lib *model.Library, ch *Change) error {
		fn(lib, ch)
		return nil
	})
}

// dbChangeErr 与 DbChange 相同，但回调返回错误时放弃本次写入：
// 不落盘、不推进 dataVersion，内存曲库保持原样。
func dbChangeErr(fn func(lib *model.Library, ch *Change) error) error {
	dbMu.Lock()
	defer dbMu.Unlock()
	lib, err := writableDBLocked()
	if err != nil {
		return err
	}
	ch := newChange()
	if err := fn(lib, ch); err != nil {
		return err
	}
	if ch.Empty() {
		return nil
	}
	if err := saveChangeLocked(ch); err != nil {
		logf("ERROR", "Failed to write the library: "+err.Error())
		return core.NewDetailError("db_save_failed", err, model.NoteParams{"detail": err.Error()})
	}
	dataVersion.Add(1)
	// 不在这里 Reset：DataVersion 变化已能让缓存按版本失效，2 秒宽限期会
	// 把扫描/刮削期间的连续写入合并成一次重建；旧视图与 Revision 仍成对返回，
	// ETag 不会提前变化导致浏览器缓存错配。配置类不写库的改动仍显式 Reset。
	return nil
}

// UpdateTracksChange 是曲目表的显式变更入口：回调只读 tracks（键→曲目）并用 ch
// 登记替换/删除的曲目，落盘只写这些行，不再遍历全库做差异比较。
func UpdateTracksChange(fn func(tracks map[string]model.Track, ch *Change)) error {
	return DbChange(func(lib *model.Library, ch *Change) {
		fn(lib.Tracks, ch)
	})
}

// ErrCorruptRecoveryIncomplete 表示损坏库恢复被拒绝，原因是本次完整扫描
// 存在读取失败/被跳过的路径；调用方可以提示坏路径清单并由用户二次确认强制恢复。
var ErrCorruptRecoveryIncomplete = errors.New("corrupt recovery incomplete")

func validateReplaceInput(lib *model.Library, allowCorruptRecovery, scanComplete, forceRecovery bool) error {
	if lib == nil {
		return fmt.Errorf("新曲库为空，拒绝替换")
	}
	if lib.Tracks == nil {
		return fmt.Errorf("新曲库 tracks 字段结构异常，拒绝替换")
	}
	if dbCorrupt.Load() {
		if !allowCorruptRecovery {
			return fmt.Errorf("曲库文件损坏，请先重新执行完整扫描后再保存")
		}
		if !scanComplete && !forceRecovery {
			return fmt.Errorf("%w：本次完整扫描不完整（存在读取失败的目录或断链），未解除曲库损坏保护；请检查音乐目录权限与挂载后重试", ErrCorruptRecoveryIncomplete)
		}
	}
	return nil
}

// replaceDBWithMergeChange 是整库替换/合并的内部实现：合并回调直接往 ch 里
// 登记变更行，不克隆整库、不做 diffDB，SQLite 只写变化行；损坏保护下的完整
// 扫描恢复走 saveDBUnlocked 整库替换，且要求本次扫描完整（scanComplete）。
// 回调可以读 cur 与改写 next，但禁止修改 cur 里的任何 map；回调返回错误时
// 放弃提交，不落盘也不改动 currentDB。
// 业务层请走 ReplaceDBWithTrackModels / DbChange。
func replaceDBWithMergeChange(next *model.Library, merge func(cur, next *model.Library, ch *Change) error, allowCorruptRecovery, scanComplete, forceRecovery bool) error {
	dbMu.Lock()
	defer dbMu.Unlock()
	if err := validateReplaceInput(next, allowCorruptRecovery, scanComplete, forceRecovery); err != nil {
		return err
	}
	cur := currentDB
	if cur == nil {
		cur = ensureDBLocked()
	}
	ch := newChange()
	if merge != nil {
		if err := merge(cur, next, ch); err != nil {
			return err
		}
	}
	// 损坏保护下的完整扫描是恢复入口：此时内存曲库可能结构异常或与磁盘不一致，
	// 显式增量无法保证清掉残留行，必须走一次整库替换，不能只写 ch 里的变化行。
	if dbCorrupt.Load() && allowCorruptRecovery {
		if !scanComplete && !forceRecovery {
			return fmt.Errorf("%w：本次完整扫描不完整（存在读取失败的目录或断链），未解除曲库损坏保护；请检查音乐目录权限与挂载后重试", ErrCorruptRecoveryIncomplete)
		}
		// 损坏库在内存里按空库启动，空结果无法区分「目录真的空了」与「目录离线/
		// 未授权/全被排除」。此时解除保护并写空库会覆盖/丢弃原数据，必须先让用户
		// 检查目录后再重试；原损坏备份保持不动。
		if len(next.Tracks) == 0 {
			return fmt.Errorf("本次完整扫描没有发现任何曲目，未解除曲库损坏保护；请检查音乐目录是否离线、未授权或被排除后重试")
		}
		// 读取失败（权限/EIO）时原文件仍在盘上，覆盖前先留档；解析损坏的情况
		// loadDB 已经把原文件改名，BackupCorrupt 返回 ErrNotExist 即视为已留档。
		if _, berr := activeRepo().BackupCorrupt(); berr != nil && !errors.Is(berr, os.ErrNotExist) {
			return fmt.Errorf("曲库恢复前无法备份原文件，拒绝覆盖：%w", berr)
		}
		// prev 必须传 nil：SQLite 的 Save 在 prev!=nil 时走增量 diff，损坏恢复的
		// 内存空库与空结果可能算出空变更而完全不写盘；传 nil 强制 saveAll 整库重写。
		if err := saveDBUnlocked(nil, next); err != nil {
			return err
		}
		currentDB = next.Clone()
		dbCorrupt.Store(false)
		dataVersion.Add(1)
		return nil
	}
	if ch.Empty() {
		// 没有实际落盘就不能解除损坏保护；否则一次空扫描会放行后续单条写。
		return nil
	}
	if err := saveChangeLocked(ch); err != nil {
		return err
	}
	if allowCorruptRecovery {
		dbCorrupt.Store(false)
	}
	dataVersion.Add(1)
	// 不在这里 Reset：DataVersion 变化已能让缓存按版本失效，2 秒宽限期会
	// 把扫描/刮削期间的连续写入合并成一次重建；旧视图与 Revision 仍成对返回，
	// ETag 不会提前变化导致浏览器缓存错配。配置类不写库的改动仍显式 Reset。
	return nil
}
