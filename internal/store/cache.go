package store

// /api/library 的聚合视图缓存。缓存本身属于状态层；具体数据怎么拼装由
// main 注入 LibraryBuilder，避免 store 反向依赖扫描/专辑等领域逻辑。

import (
	"strconv"
	"sync"
	"time"
)

// LibraryBuilder 由装配层注入，返回一次完整的曲库视图。
var LibraryBuilder func() LibraryPayload

// LibraryPayload 是曲库聚合视图的原始 JSON 数据（由 scan 层拼装，字段随前端协议
// 演进）。它只用于 /api/library 缓存与只读投影，不是业务实体；实体读写走 model。
type LibraryPayload map[string]any

// cacheMaxAge 只是最后兜底：正常失效由曲库版本号和 Reset() 驱动。
// 留一个较长上限，防止某条写路径漏了失效通知时缓存永久不刷新。
const cacheMaxAge = 5 * time.Minute

// cacheDriftGrace：扫描/整理正在跑时 DataVersion 几乎每首都在变，
// 严格按版本号比对会让每个 /api/library 请求都全量重建并在 buildMu 排队。
// 版本不一致时允许 2 秒内的结果继续服务，把并发突发收敛成每 2 秒一次构建；
// 扫描结束后版本稳定，自然回到长缓存。
const cacheDriftGrace = 2 * time.Second

func (c *LibraryCacheT) fresh(ver uint64) bool {
	return c.data != nil && time.Since(c.at) < cacheMaxAge &&
		(c.version == ver || time.Since(c.at) < cacheDriftGrace)
}

type LibraryCacheT struct {
	mu      sync.RWMutex
	buildMu sync.Mutex
	data    LibraryPayload
	at      time.Time
	gen     uint64
	version uint64 // 构建 data 时观察到的曲库版本号
}

var libraryCache = &LibraryCacheT{}

func LibraryCache() *LibraryCacheT { return libraryCache }

// Revision 供 HTTP 层做 ETag：曲库数据版本与失效代数任一变化都说明内容可能已变。
// 只看 DataVersion 不够 —— 改专辑元数据走的是 Reset()，不递增 DataVersion，
// 若 ETag 不变，浏览器会拿到 304 并继续显示旧内容。
func (c *LibraryCacheT) Revision() string {
	c.mu.RLock()
	s := strconv.FormatUint(c.version, 10) + "." + strconv.FormatUint(c.gen, 10)
	c.mu.RUnlock()
	return s
}

// Reset 让缓存失效。gen 用于丢弃「构建期间发生过 Reset」的过期结果。
func (c *LibraryCacheT) Reset() {
	c.mu.Lock()
	c.data = nil
	c.gen++
	c.mu.Unlock()
}

func (c *LibraryCacheT) Get() LibraryPayload {
	d, _, _ := c.getSnapshot()
	return d
}

// GetWithRevision 在同一个快照里返回曲库视图和对应的 revision（version.gen）。
// 调用方按这个 revision 缓存投影，避免「先 Get 再读 Revision」之间刚好发生
// 写入/重建，把旧数据标成新版本缓存下来。
func (c *LibraryCacheT) GetWithRevision() (LibraryPayload, string) {
	d, ver, gen := c.getSnapshot()
	return d, strconv.FormatUint(ver, 10) + "." + strconv.FormatUint(gen, 10)
}

func (c *LibraryCacheT) getSnapshot() (LibraryPayload, uint64, uint64) {
	ver := DataVersion()
	c.mu.RLock()
	if c.fresh(ver) {
		d := c.data
		cv, cg := c.version, c.gen
		c.mu.RUnlock()
		return d, cv, cg
	}
	gen := c.gen
	c.mu.RUnlock()

	// 构建不持读写锁：曲库视图构建会扫目录、找封面，慢的时候不该把
	// /api/library 的所有并发请求一起堵住。buildMu 只合并同时到达的重复构建。
	c.buildMu.Lock()
	defer c.buildMu.Unlock()

	// 等锁期间可能已有别的请求构建完，再检查一次（含版本号/漂移宽限）。
	ver = DataVersion()
	c.mu.RLock()
	if gen == c.gen && c.fresh(ver) {
		d := c.data
		cv, cg := c.version, c.gen
		c.mu.RUnlock()
		return d, cv, cg
	}
	c.mu.RUnlock()

	builder := LibraryBuilder
	if builder == nil {
		// 装配层还没注入（单测或启动早期）时返回空视图，避免 nil 调用 panic。
		return LibraryPayload{}, DataVersion(), gen
	}
	data := builder()
	// 构建期间曲库被写过也照存：fresh() 会在 2 秒漂移宽限内继续用这份结果，
	// 避免扫描时每个请求都全量重建；宽限过后版本不一致，下一次请求自然重建。
	// 只有构建期间被 Reset() 才丢弃（下面 gen 检查）。

	c.mu.Lock()
	// 构建期间若被 Reset，丢弃这次结果，避免把旧数据重新写回缓存。
	if gen == c.gen {
		c.data = data
		c.at = time.Now()
		// 构建期间曲库可能又变过版本：这里重读一次再落 stamp。
		// 继续用构建前的 ver 会让刚生成的快照立刻「过期」，下一请求马上重建，
		// ETag 也停在旧值。数据本身允许 2 秒漂移，版本号应以当前为准。
		c.version = DataVersion()
	}
	d := c.data
	cv, cg := c.version, c.gen
	c.mu.Unlock()
	if d != nil {
		return d, cv, cg
	}
	// 构建结果因期间发生 Reset 被丢弃：返回这份一次性结果，revision 用构建前
	// 的 gen，避免和 Reset 后的新缓存键撞车。
	return data, ver, gen
}
