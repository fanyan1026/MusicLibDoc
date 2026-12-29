package httpkit

import (
	"container/list"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
)

// WeakETag 生成弱 ETag：只声明语义等价，不追求逐字节一致。
// 用 FNV-1a 而不是 crypto/sha256，是因为标签只在进程内比较，不需要抗碰撞强度。
func WeakETag(parts ...string) string {
	const offset64 = 14695981039346656037
	const prime64 = 1099511628211
	h := uint64(offset64)
	for _, p := range parts {
		for i := 0; i < len(p); i++ {
			h ^= uint64(p[i])
			h *= prime64
		}
		h ^= uint64('|')
		h *= prime64
	}
	return "W/\"" + fmt.Sprintf("%x", h) + "\""
}

// IfNoneMatch 判断 If-None-Match 是否命中。按 RFC 9110 处理逗号列表与 W/ 前缀。
// 特别注意 "*" 不当作命中：GET 上的 "*" 语义是「资源存在就 304」，一旦网关或
// 中间层把条件头改写成 "*"（飞牛网关实测会这样），照字面返回 304 会让浏览器
// 在数据已更新后继续使用旧缓存。宁可多发一次完整响应，也不返回错误的 304。
func IfNoneMatch(header, etag string) bool {
	if header == "" {
		return false
	}
	bare := strings.TrimPrefix(etag, "W/")
	for _, raw := range strings.Split(header, ",") {
		t := strings.TrimSpace(raw)
		if t == "" || t == "*" {
			continue
		}
		if strings.TrimPrefix(t, "W/") == bare {
			return true
		}
	}
	return false
}

// ContentTag 对正文做 FNV-1a 摘要，作为 ETag 的内容维度。
func ContentTag(b []byte) string {
	const offset64 = 14695981039346656037
	const prime64 = 1099511628211
	h := uint64(offset64)
	for _, c := range b {
		h ^= uint64(c)
		h *= prime64
	}
	return fmt.Sprintf("%x", h)
}

// CacheKey 是派生视图响应缓存的命名空间键。构造时强制带非空 namespace，
// 避免不同接口共用同一个裸 ETag；调用方仍须把响应的全部隔离维度（库版本、
// 投影、访客身份、用户身份、查询参数等）作为 parts 传入。
type CacheKey struct {
	namespace string
	etag      string
}

// NewCacheKey 构造带 v1 命名空间的缓存键；namespace 为空时返回零值，
// WriteJSONCacheable 会退化为普通 JSON 响应而不是启用共享缓存。
func NewCacheKey(namespace string, parts ...string) CacheKey {
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		return CacheKey{}
	}
	all := make([]string, 0, len(parts)+2)
	all = append(all, "httpkit-cache-v1", ns)
	all = append(all, parts...)
	return CacheKey{namespace: ns, etag: WeakETag(all...)}
}

// Valid 报告缓存键是否可参与正文缓存与 ETag/304 流程。
func (k CacheKey) Valid() bool { return k.namespace != "" && k.etag != "" }

func (k CacheKey) bodyKey() string { return k.namespace + "\x00" + k.etag }

// CacheStats 是 JSON 条件请求缓存的累计计数：Checks 为带 ETag 的响应次数，
// NotModified 为其中直接返回 304 的次数，用于 /debug/metrics 观察缓存命中率。
type CacheStats struct {
	Checks      uint64 `json:"checks"`
	NotModified uint64 `json:"not_modified"`
}

var (
	jsonCacheChecks      atomic.Uint64
	jsonCacheNotModified atomic.Uint64
)

// CacheStatsSnapshot 返回 JSON 条件请求缓存计数快照。
func CacheStatsSnapshot() CacheStats {
	return CacheStats{Checks: jsonCacheChecks.Load(), NotModified: jsonCacheNotModified.Load()}
}

// jsonBodyCache 缓存最近成功编码的响应正文与 ETag（小容量 LRU），避免条件请求 304
// 仍然全量序列化并哈希整个曲库 JSON。key 是调用方传入的内容维度标签：
// 曲库修订号、数据版本、viewer/skeleton 和用户身份都已编进标签，标签变化
// 即缓存失效。保留少量条目，让 /api/library 与 /api/tracks 交替请求时不会
// 互相把对方踢掉，同时把常驻内存限制固定条数。
const jsonBodyCacheMax = 4

var jsonBodyCache = newJSONBodyLRU(jsonBodyCacheMax)

type jsonBodyLRU struct {
	mu    sync.Mutex
	max   int
	items map[string]*list.Element
	order *list.List
}

type jsonBodyEntry struct {
	key  string
	body []byte
	tag  string
}

func newJSONBodyLRU(max int) *jsonBodyLRU {
	return &jsonBodyLRU{max: max, items: make(map[string]*list.Element, max), order: list.New()}
}

func (c *jsonBodyLRU) get(key string) ([]byte, string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		c.order.MoveToFront(el)
		e := el.Value.(jsonBodyEntry)
		return e.body, e.tag, true
	}
	return nil, "", false
}

func (c *jsonBodyLRU) put(key string, body []byte, tag string) {
	if c.max <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		el.Value = jsonBodyEntry{key: key, body: body, tag: tag}
		c.order.MoveToFront(el)
		return
	}
	el := c.order.PushFront(jsonBodyEntry{key: key, body: body, tag: tag})
	c.items[key] = el
	for c.order.Len() > c.max {
		oldest := c.order.Back()
		if oldest == nil {
			break
		}
		c.order.Remove(oldest)
		delete(c.items, oldest.Value.(jsonBodyEntry).key)
	}
}

func (c *jsonBodyLRU) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.items)
}

func cachedJSONBody(v any, key CacheKey) (body []byte, tag string, err error) {
	cacheKey := key.bodyKey()
	if body, tag, ok := jsonBodyCache.get(cacheKey); ok {
		return body, tag, nil
	}
	body, err = EncodeJSONBody(v)
	if err != nil {
		return nil, "", err
	}
	// 正文摘要参与 ETag：调用方给的 revision / dataVersion 都是进程内计数器，
	// 重启后归零；只凭计数器，扫描前「空曲库」和扫描后「有专辑」可能拿到同一个
	// 标签，浏览器 304 之后继续沿用旧正文（列表刷不出来）。带上正文摘要后，
	// 内容一变标签必变，缓存只在真正相同时命中。
	tag = WeakETag(key.etag, ContentTag(body))
	jsonBodyCache.put(cacheKey, body, tag)
	return body, tag, nil
}

// cachePrivateNoCache 只允许浏览器（单用户）缓存，且每次使用前必须回源验证。
const cachePrivateNoCache = "private, no-cache"

// WriteJSONCacheable 用于可重复读取的派生视图（曲库视图、曲目列表）：
// 带 ETag + private,no-cache，客户端下次带 If-None-Match 就能拿到 304，省掉
// 整包序列化与传输。no-cache 表示「可以存，但每次使用前必须回来验证」，
// 与 no-store 不同；private 表示「只准存进单用户缓存（浏览器）」，共享缓存
// 根本不落盘。
func WriteJSONCacheable(w http.ResponseWriter, r *http.Request, code int, v any, key CacheKey) {
	if !key.Valid() {
		WriteJSON(w, code, v)
		return
	}
	body, tag, err := cachedJSONBody(v, key)
	if err != nil {
		WriteJSONWithCacheControl(w, code, v, "no-store")
		return
	}
	w.Header().Set("ETag", tag)
	// 同一 ETag 对匿名、登录用户、普通访客可能不同（viewer 过滤会剥掉部署
	// 路径）。飞牛网关模式下身份来自 X-Trim-Userid / X-Trim-Isadmin 请求头，
	// 没有会话 Cookie：只声明 Vary: Cookie 对中间/共享缓存是无效的，viewer
	// 可能直接命中管理员的缓存条目并拿到未裁剪的 album_dir。这里三个维度都
	// 声明，同时把 Cache-Control 收到 private，双层保证共享缓存不会串号。
	w.Header().Add("Vary", "Cookie")
	w.Header().Add("Vary", "X-Trim-Userid")
	w.Header().Add("Vary", "X-Trim-Isadmin")
	w.Header().Add("Vary", "X-Trim-Username")
	jsonCacheChecks.Add(1)
	if r != nil && IfNoneMatch(r.Header.Get("If-None-Match"), tag) {
		jsonCacheNotModified.Add(1)
		w.Header().Set("Cache-Control", cachePrivateNoCache)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", cachePrivateNoCache)
	w.WriteHeader(code)
	_, _ = w.Write(body) // #nosec G705 -- 响应已被 JSON 编码，Content-Type 为 application/json
}
