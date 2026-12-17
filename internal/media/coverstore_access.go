package media

// 封面访问时间：内存计数 + 批量落盘，供 GC 判断冷热。
import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

var (
	coverAccessMu     sync.Mutex
	coverAccess       = map[string]int64{}
	coverAccessLoaded bool
	// 访问表有未落盘的改动（读取合并或上次写盘失败），下一轮 GC 要重试写入。
	coverAccessDirty bool
	// 读失败后的退避时间点：避免每个封面请求/每个 GC 候选都重读打不开的 access.json。
	coverAccessNextLoadAt int64
	// coverAccessTouchGen 每次 touchCover 递增。pruneCoverAccess 在「快照 → 写盘」
	// 之间会短暂释放锁，写盘成功后要用它判断期间是否有新命中（否则会把新命中
	// 置的 dirty 清掉，值永远不落盘）。
	coverAccessTouchGen int64
)

const coverAccessRetryInterval = 30 * time.Second

// readCoverAccessFile 供测试统计真实读盘次数；生产环境就是 os.ReadFile。
var readCoverAccessFile = os.ReadFile

// removeCoverFile 供测试模拟文件已消失；生产环境就是 os.Remove。
var removeCoverFile = os.Remove

// readCoverDir 供测试注入 DirEntry（例如模拟 Info 失败）；生产环境就是 os.ReadDir。
var readCoverDir = os.ReadDir

func coverAccessFile() string {
	return filepath.Join(store.DataDir(), "covers", "access.json")
}

// ensureCoverAccessLoadedLocked 返回访问表是否可用。
// 失败时有 30 秒退避，期间不再读盘；成功加载时磁盘旧值不会覆盖内存里更新的命中。
func ensureCoverAccessLoadedLocked() bool {
	if coverAccessLoaded {
		return true
	}
	now := time.Now().Unix()
	if now < coverAccessNextLoadAt {
		return false
	}
	// 在读之前先记录退避点：即使这次失败，30 秒内也不会再有第二次磁盘读。
	coverAccessNextLoadAt = now + int64(coverAccessRetryInterval/time.Second)
	b, err := readCoverAccessFile(coverAccessFile())
	if err != nil {
		if os.IsNotExist(err) {
			// 还没有 access.json：视为空表，后续 GC 正常写入即可。
			coverAccessLoaded = true
			return true
		}
		// 其它错误（权限/IO）：保持「未加载」，本次调用方应跳过 access 读写；
		// 不能直接标记已加载，否则 GC 会用空表覆盖掉原有访问时间。
		noteCoverFileReadErr(coverAccessFile(), err)
		return false
	}
	var m map[string]int64
	if err := json.Unmarshal(b, &m); err != nil {
		// 内容损坏无法恢复：记一条日志后按空表继续，GC 会重写一份。
		store.Logf("WARN", "Cover cache access table corrupted; rebuilt as empty: "+err.Error())
		coverAccessLoaded = true
		// 即使 keep 恰好和内存表一致也要重写，避免损坏文件一直留着。
		coverAccessDirty = true
		return true
	}
	for k, v := range m {
		cur, ok := coverAccess[k]
		if !ok {
			// 磁盘独有：直接加载，不算内存/磁盘不一致。
			coverAccess[k] = v
			continue
		}
		if v > cur {
			// 磁盘更新的值优先；内存表因此需要回写。
			coverAccess[k] = v
			coverAccessDirty = true
		} else if v != cur {
			// 读失败期间 touchCover 记的新命中更晚，保留内存值并等待回写。
			coverAccessDirty = true
		}
	}
	// 内存里有、磁盘里没有的命中同样需要落盘。
	for k := range coverAccess {
		if _, ok := m[k]; !ok {
			coverAccessDirty = true
			break
		}
	}
	coverAccessLoaded = true
	return true
}
func writeCoverAccessFile(m map[string]int64) error {
	if err := os.MkdirAll(filepath.Dir(coverAccessFile()), 0o750); err != nil {
		store.Logf("WARN", "Failed to write the cover cache access table: "+err.Error())
		return err
	}
	b, err := json.Marshal(m)
	if err != nil {
		store.Logf("WARN", "Failed to serialize the cover cache access table: "+err.Error())
		return err
	}
	// GC 的实际文件删除已在锁外进行；访问表写入仍走统一的读锁与路径等待，
	// 避免和 tmp 清理或另一份 access.json 写入交错。
	if err := WriteCoverFileAtomic(coverAccessFile(), b); err != nil {
		store.Logf("WARN", "Failed to write the cover cache access table: "+err.Error())
		return err
	}
	return nil
}
func touchCover(hash string) {
	if !IsCoverHash(hash) {
		return
	}
	// 只更新内存，不读盘：封面请求路径上不能因为 access.json 读不了而卡住。
	coverAccessMu.Lock()
	coverAccess[hash] = time.Now().Unix()
	// 标记待回写：即使已经加载过 access.json，新命中也要在下次 GC 末尾落盘，
	// 否则进程重启后热点保护丢失，刚看过的无引用封面可能被自动回收。
	coverAccessDirty = true
	coverAccessTouchGen++
	coverAccessMu.Unlock()
	// 不在这里落盘：首次访问或第 200 次访问都不应唤醒数据盘。
	// access.json 由 GC 末尾的 pruneCoverAccess 一次性写入；进程异常退出时
	// 丢失近期访问时间只会影响回收顺序，文件 mtime 仍是可用兜底。
}
func coverAccessAt(hash string) (int64, bool) {
	coverAccessMu.Lock()
	defer coverAccessMu.Unlock()
	if !ensureCoverAccessLoadedLocked() {
		return 0, false
	}
	v, ok := coverAccess[hash]
	return v, ok
}

// coverAccessAtMemory 只看内存命中，不触发读盘：访问表不可读时用它兜底。
func coverAccessAtMemory(hash string) int64 {
	coverAccessMu.Lock()
	defer coverAccessMu.Unlock()
	return coverAccess[hash]
}

// pruneCoverAccess 丢弃已不存在的哈希记录，并在有变化时落盘。
// 访问表读不出来时直接跳过：不能用不完整数据覆盖 access.json。
func pruneCoverAccess(keep map[string]int64) {
	coverAccessMu.Lock()
	if !ensureCoverAccessLoadedLocked() {
		coverAccessMu.Unlock()
		store.Logf("WARN", "Cover cache access table temporarily unreadable; skipping access pruning this time (no write)")
		return
	}
	snap := make(map[string]int64, len(keep))
	for h := range keep {
		if at, ok := coverAccess[h]; ok {
			snap[h] = at
			continue
		}
		snap[h] = 0
	}
	changed := len(coverAccess) != len(snap)
	if !changed {
		for h, at := range snap {
			if old, ok := coverAccess[h]; !ok || old != at {
				changed = true
				break
			}
		}
	}
	// 上次写盘失败（coverAccessDirty）时，即使本轮内容没变也要重试一次。
	needWrite := changed || coverAccessDirty
	// 记下写盘代次：写盘期间可能有人 touchCover（并发看图），它的命中不在
	// out 里，不能在这之后把 dirty 当成已回写清掉。
	gen := coverAccessTouchGen
	coverAccess = snap
	out := make(map[string]int64, len(snap))
	for k, v := range snap {
		out[k] = v
	}
	coverAccessMu.Unlock()
	if needWrite {
		if err := writeCoverAccessFile(out); err != nil {
			coverAccessMu.Lock()
			coverAccessDirty = true
			coverAccessMu.Unlock()
			return
		}
		coverAccessMu.Lock()
		if coverAccessTouchGen == gen {
			coverAccessDirty = false
		} else {
			// 写盘期间有新命中：保持待回写，下一轮 GC 会把它一起落盘。
			coverAccessDirty = true
		}
		coverAccessMu.Unlock()
	}
}
