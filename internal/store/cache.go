package store

// /api/library 的短时缓存。缓存本身属于状态层；具体数据怎么拼装由
// main 注入 LibraryBuilder，避免 store 反向依赖扫描/专辑等领域逻辑。

import (
	"sync"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// LibraryBuilder 由装配层注入，返回一次完整的曲库视图。
var LibraryBuilder func() core.Obj

type LibraryCacheT struct {
	mu      sync.RWMutex
	buildMu sync.Mutex
	data    core.Obj
	at      time.Time
	gen     uint64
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
	c.mu.RLock()
	if c.data != nil && time.Since(c.at) < 10*time.Second {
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

	c.mu.RLock()
	if gen == c.gen && c.data != nil && time.Since(c.at) < 10*time.Second {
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

	c.mu.Lock()
	// 构建期间若被 Reset，丢弃这次结果，避免把旧数据重新写回缓存。
	if gen == c.gen {
		c.data = data
		c.at = time.Now()
	}
	d := c.data
	c.mu.Unlock()
	if d != nil {
		return d
	}
	return data
}
