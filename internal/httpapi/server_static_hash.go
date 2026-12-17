package httpapi

// 静态资源的缓存策略与 ETag：按扩展名决定「每次回来验证」还是长缓存，
// ETag 取文件内容哈希并按 rel 缓存在 sync.Map 里。

import (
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

// staticETag 给 embed.FS 里的静态文件算弱 ETag，并按路径缓存。
// embed.FS 没有修改时间，http.FileServer 也不生成 ETag，配合 no-cache 就等于
// 每次打开页面都把所有脚本整包重传；前端拆成原生 ES module 后变成上百个文件，
// 这个代价被放大。内容没变就回 304，升级后内容变了标签自然变化。
func staticETag(assets fs.FS, rel string, cache *sync.Map) (string, bool) {
	if v, ok := cache.Load(rel); ok {
		tag, _ := v.(string)
		return tag, tag != ""
	}
	b, err := fs.ReadFile(assets, rel)
	if err != nil {
		// 读不到（目录、不存在）记空串，交给 FileServer 走它自己的 404。
		cache.Store(rel, "")
		return "", false
	}
	tag := weakETag(VERSION, rel, string(b))
	cache.Store(rel, tag)
	return tag, true
}

// WriteJSONCacheable 用于可重复读取的派生视图（曲库视图、曲目列表）：
// 带 ETag + private,no-cache，客户端下次带 If-None-Match 就能拿到 304，省掉
// 整包序列化与传输。no-cache 表示「可以存，但每次使用前必须回来验证」，
// 与 no-store 不同；private 表示「只准存进单用户缓存（浏览器）」，共享缓存
// 根本不落盘。
