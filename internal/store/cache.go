package store

// /api/library 的聚合视图缓存。缓存本身属于状态层；具体数据怎么拼装由
// main 注入 LibraryBuilder，避免 store 反向依赖扫描/专辑等领域逻辑。

import (
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// LibraryBuilder 由装配层注入，返回一次完整的曲库视图。
var LibraryBuilder func() core.Obj

// cacheMaxAge 只是最后兜底：正常失效由曲库版本号和 Reset() 驱动。
// 留一个较长上限，防止某条写路径漏了失效通知时缓存永久不刷新。
const cacheMaxAge = 5 * time.Minute

type LibraryCacheT struct {
	mu      sync.RWMutex
	buildMu sync.Mutex
	data    core.Obj
	at      time.Time
	gen     uint64
	version uint64 // 构建 data 时观察到的曲库版本号
}

var libraryCache = &LibraryCacheT{}

func LibraryCache() *LibraryCacheT { return libraryCache }

// Reset 让缓存失效。gen 用于丢弃「构建期间发生过 Reset」的过期结果。
func (c *LibraryCacheT) Reset() {
	c.mu.Lock()
	c.data = nil
	c.gen++
	c.mu.Unlock()
}

func (c *LibraryCacheT) Get() core.Obj {
	ver := DataVersion()
	c.mu.RLock()
	if c.data != nil && c.version == ver && time.Since(c.at) < cacheMaxAge {
		d := c.data
		c.mu.RUnlock()
		return d
	}
	gen := c.gen
	c.mu.RUnlock()

	// 构建不持读写锁：buildLibrary 会扫目录、找封面，慢的时候不该把
	// /api/library 的所有并发请求一起堵住。buildMu 只合并同时到达的重复构建。
	c.buildMu.Lock()
	defer c.buildMu.Unlock()

	// 等锁期间可能已有别的请求构建完，再检查一次（含版本号）。
	ver = DataVersion()
	c.mu.RLock()
	if gen == c.gen && c.data != nil && c.version == ver && time.Since(c.at) < cacheMaxAge {
		d := c.data
		c.mu.RUnlock()
		return d
	}
	c.mu.RUnlock()

	builder := LibraryBuilder
	if builder == nil {
		// 装配层还没注入（单测或启动早期）时返回空视图，避免 nil 调用 panic。
		return core.Obj{}
	}
	data := builder()
	// 构建期间如果曲库被写过，这次结果基于旧快照，不能写进缓存；
	// 直接返回给本次请求即可，下一个请求会按新版本重建。
	verAfter := DataVersion()
	if verAfter != ver {
		return data
	}

	c.mu.Lock()
	// 构建期间若被 Reset，丢弃这次结果，避免把旧数据重新写回缓存。
	if gen == c.gen {
		c.data = data
		c.at = time.Now()
		c.version = ver
	}
	d := c.data
	c.mu.Unlock()
	if d != nil {
		return d
	}
	return data
}
