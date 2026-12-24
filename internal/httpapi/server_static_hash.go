package httpapi

// 静态资源的缓存策略与 ETag：按扩展名决定「每次回来验证」还是长缓存，
// ETag 取文件内容哈希并按「静态根身份 + 路径」缓存在有界 LRU 里。

import (
	"container/list"
	"io/fs"
	"path"
	"strings"
	"sync"
)

// cacheableStatic 判断静态资源是否要按「每次回来验证」处理。
func cacheableStatic(p string) bool {
	switch path.Ext(p) {
	case ".html", ".js", ".mjs", ".css", "":
		return true
	}
	return false
}

// staticRelPath 把请求路径换成 embed.FS 内的相对路径；目录、越界路径返回 false。
func staticRelPath(p string) (string, bool) {
	clean := path.Clean("/" + p)
	if clean == "/" || strings.Contains(clean, "..") {
		return "", false
	}
	return strings.TrimPrefix(clean, "/"), true
}

// staticETag 给 embed.FS 里的静态文件算弱 ETag，并按「静态根身份 + 路径」缓存在有界 LRU 里。
// embed.FS 没有修改时间，http.FileServer 也不生成 ETag，配合 no-cache 就等于
// 每次打开页面都把所有脚本整包重传；前端拆成原生 ES module 后变成上百个文件，
// 这个代价被放大。内容没变就回 304，升级后内容变了标签自然变化。
//
// 只缓存成功读到的文件：目录/不存在的路径可能被公开请求任意构造，不能写进缓存；
// LRU 容量固定，避免长期运行后 map 随历史文件/探测路径无限增长。
func staticETag(assets fs.FS, rootID, rel string, cache *staticETagLRU) (string, bool) {
	key := rootID + "\x00" + rel
	if tag, ok := cache.get(key); ok {
		return tag, true
	}
	b, err := fs.ReadFile(assets, rel)
	if err != nil {
		// 读不到（目录、不存在）不缓存，交给 FileServer 走它自己的 404。
		return "", false
	}
	tag := weakETag(VERSION, rel, string(b))
	cache.put(key, tag)
	return tag, true
}

// staticETagLRU 是静态资源内容 ETag 的小型有界缓存；max<=0 时不保留条目。
type staticETagLRU struct {
	mu      sync.Mutex
	max     int
	entries map[string]*list.Element
	order   *list.List
}

type staticETagEntry struct {
	key string
	tag string
}

func newStaticETagLRU(max int) *staticETagLRU {
	return &staticETagLRU{max: max, entries: make(map[string]*list.Element, max), order: list.New()}
}

func (c *staticETagLRU) get(key string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.entries[key]; ok {
		c.order.MoveToFront(el)
		return el.Value.(staticETagEntry).tag, true
	}
	return "", false
}

func (c *staticETagLRU) put(key, tag string) {
	if c.max <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.entries[key]; ok {
		el.Value = staticETagEntry{key: key, tag: tag}
		c.order.MoveToFront(el)
		return
	}
	el := c.order.PushFront(staticETagEntry{key: key, tag: tag})
	c.entries[key] = el
	for c.order.Len() > c.max {
		oldest := c.order.Back()
		if oldest == nil {
			break
		}
		c.order.Remove(oldest)
		delete(c.entries, oldest.Value.(staticETagEntry).key)
	}
}

func (c *staticETagLRU) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// WriteJSONCacheable 用于可重复读取的派生视图（曲库视图、曲目列表）：
// 带 ETag + private,no-cache，客户端下次带 If-None-Match 就能拿到 304，省掉
// 整包序列化与传输。no-cache 表示「可以存，但每次使用前必须回来验证」，
// 与 no-store 不同；private 表示「只准存进单用户缓存（浏览器）」，共享缓存
// 根本不落盘。
