package store

// /api/library 的聚合视图缓存。缓存本身属于状态层；具体数据怎么拼装由
// main 注入 LibraryBuilder，避免 store 反向依赖扫描/专辑等领域逻辑。

import (
	"strconv"
	"sync"
	"time"
)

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
	return c.data != nil && payloadFresh(c.at, c.version, ver)
}

func payloadFresh(at time.Time, cachedVer, ver uint64) bool {
	age := time.Since(at)
	return age < cacheMaxAge && (cachedVer == ver || age < cacheDriftGrace)
}

type skeletonCacheEntry struct {
	data    LibraryPayload
	at      time.Time
	version uint64
	gen     uint64
}

type LibraryCacheT struct {
	mu      sync.RWMutex
	buildMu sync.Mutex
	data    LibraryPayload
	at      time.Time
	gen     uint64
	version uint64 // 构建 data 时观察到的曲库版本号
	// skel 是骨架原始视图缓存（按 compact 区分），与完整视图一样遵循
	// 版本失效、2 秒漂移宽限和 Reset 失效，避免只走骨架时绕过限流。
	skel        map[bool]skeletonCacheEntry
	skelBuildMu sync.Mutex
	// 构建器归属缓存实例：由组合根显式安装，不再通过包级可变变量跨包注入。
	libraryBuilder  func() LibraryPayload
	skeletonBuilder func(compact bool) LibraryPayload
}

var libraryCache = &LibraryCacheT{}

func LibraryCache() *LibraryCacheT { return libraryCache }

// SetBuilders 显式安装曲库视图与骨架视图构建器；nil 表示当前环境未装配。
func (c *LibraryCacheT) SetBuilders(full func() LibraryPayload, skeleton func(compact bool) LibraryPayload) {
	c.mu.Lock()
	c.libraryBuilder = full
	c.skeletonBuilder = skeleton
	c.mu.Unlock()
}

// SetLibraryBuilder 只替换完整视图构建器，并返回旧值，供测试用后恢复。
func (c *LibraryCacheT) SetLibraryBuilder(full func() LibraryPayload) func() LibraryPayload {
	c.mu.Lock()
	old := c.libraryBuilder
	c.libraryBuilder = full
	c.mu.Unlock()
	return old
}

// SetSkeletonBuilder 只替换骨架视图构建器，并返回旧值，供测试用后恢复。
func (c *LibraryCacheT) SetSkeletonBuilder(skeleton func(compact bool) LibraryPayload) func(compact bool) LibraryPayload {
	c.mu.Lock()
	old := c.skeletonBuilder
	c.skeletonBuilder = skeleton
	c.mu.Unlock()
	return old
}

// Revision 供 HTTP 层做 ETag：曲库数据版本与失效代数任一变化都说明内容可能已变。
// 只看 DataVersion 不够 —— 改专辑元数据走的是 Reset()，不递增 DataVersion，
// 若 ETag 不变，浏览器会拿到 304 并继续显示旧内容。
func (c *LibraryCacheT) Revision() string {
	c.mu.RLock()
	s := strconv.FormatUint(c.version, 10) + "." + strconv.FormatUint(c.gen, 10)
	c.mu.RUnlock()
	return s
}

// SkeletonWithRevision 返回列表页骨架原始视图与版本号。缓存语义与完整视图一致：
// DataVersion 变化后重建，但扫描/整理期间同样有 2 秒漂移宽限，避免每个请求都
// 重建十万级骨架；Reset 立即失效。未注入 builder 或 builder 返回 nil 时 ok=false，
// 调用方回退完整视图裁剪。
func (c *LibraryCacheT) SkeletonWithRevision(compact bool) (LibraryPayload, string, bool) {
	c.mu.RLock()
	builder := c.skeletonBuilder
	c.mu.RUnlock()
	if builder == nil {
		return nil, "", false
	}
	if data, rev, ok := c.cachedSkeleton(compact, DataVersion()); ok {
		return data, rev, true
	}
	c.skelBuildMu.Lock()
	defer c.skelBuildMu.Unlock()
	ver := DataVersion()
	c.mu.RLock()
	gen := c.gen
	c.mu.RUnlock()
	if data, rev, ok := c.cachedSkeleton(compact, ver); ok {
		return data, rev, true
	}
	data := builder(compact)
	if data == nil {
		return nil, "", false
	}
	return c.storeSkeleton(compact, data, ver, gen), formatRevision(ver, gen), true
}

func (c *LibraryCacheT) cachedSkeleton(compact bool, ver uint64) (LibraryPayload, string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	e, ok := c.skel[compact]
	if !ok || e.gen != c.gen || !payloadFresh(e.at, e.version, ver) {
		return nil, "", false
	}
	return e.data, formatRevision(e.version, e.gen), true
}

func (c *LibraryCacheT) storeSkeleton(compact bool, data LibraryPayload, ver, gen uint64) LibraryPayload {
	c.mu.Lock()
	defer c.mu.Unlock()
	if gen != c.gen {
		return data
	}
	if c.skel == nil {
		c.skel = map[bool]skeletonCacheEntry{}
	}
	c.skel[compact] = skeletonCacheEntry{data: data, at: time.Now(), version: ver, gen: gen}
	return data
}

func formatRevision(ver, gen uint64) string {
	return strconv.FormatUint(ver, 10) + "." + strconv.FormatUint(gen, 10)
}

// Reset 让缓存失效。gen 用于丢弃「构建期间发生过 Reset」的过期结果。
func (c *LibraryCacheT) Reset() {
	c.mu.Lock()
	c.data = nil
	c.skel = nil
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

	c.mu.RLock()
	builder := c.libraryBuilder
	c.mu.RUnlock()
	if builder == nil {
		// 装配层还没注入（单测或启动早期）时返回空视图，避免 nil 调用 panic。
		return LibraryPayload{}, DataVersion(), gen
	}
	data := builder()
	// 构建期间曲库被写过也照存，但版本号必须保持构建开始时的 ver：
	// fresh() 会在 2 秒漂移宽限内继续用这份结果，避免扫描时每个请求都全量重建；
	// 宽限过后 version 与当前 DataVersion 不一致，下一次请求自然重建。
	// 不能把旧数据标成构建结束时的 DataVersion，否则它会一直「看起来是最新的」，
	// 直到 cacheMaxAge（5 分钟）才失效。只有构建期间被 Reset() 才丢弃。

	c.mu.Lock()
	// 构建期间若被 Reset，丢弃这次结果，避免把旧数据重新写回缓存。
	if gen == c.gen {
		c.data = data
		c.at = time.Now()
		c.version = ver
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
