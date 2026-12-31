package httpapi

// 本文件承接静态资源与首页：newStaticRoot(assets, sub) 构造静态文件和首页 handler。

import (
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// staticETagCache 缓存静态资源内容哈希：静态文件内容在进程内不变，
// ETag 只算一次；键含静态根身份与 embed.FS 内的相对路径，容量有上限。
const staticETagCacheMax = 512

var staticETagCache = newStaticETagLRU(staticETagCacheMax)

var staticRootSeq atomic.Uint64

// StaticCacheStats 是静态资源条件请求的累计计数，供 /debug/metrics 观察 304 命中率。
type StaticCacheStats struct {
	Checks      uint64 `json:"checks"`
	NotModified uint64 `json:"not_modified"`
}

var (
	staticCacheChecks      atomic.Uint64
	staticCacheNotModified atomic.Uint64
)

// StaticCacheStatsSnapshot 返回静态资源条件请求计数快照。
func StaticCacheStatsSnapshot() StaticCacheStats {
	return StaticCacheStats{Checks: staticCacheChecks.Load(), NotModified: staticCacheNotModified.Load()}
}

func newStaticRoot(assets fs.FS, sub fs.FS) http.HandlerFunc {
	rootID := fmt.Sprintf("root-%d", staticRootSeq.Add(1))
	fileServer := http.FileServer(http.FS(sub))
	// 新版前端是 Vite 单入口 SPA：主界面与登录页共用 web/dist/index.html，
	// 脚本、样式和 i18n 词典全部打进 web/dist/assets/*，这里单独挂一份 dist 资源根。
	var distAssets fs.FS
	var distServer http.Handler
	if dist, err := fs.Sub(assets, "web/dist/assets"); err == nil {
		if _, err := fs.ReadDir(dist, "."); err == nil {
			distAssets = dist
			distServer = http.StripPrefix("/assets/", http.FileServer(http.FS(dist)))
		}
	}
	return func(w http.ResponseWriter, r *http.Request) {
		// 页面/脚本/样式每次启动都重新校验：手机浏览器常把旧版 UI 缓存住，
		// 表现就是「手机端跟不上 Web 端」。embed.FS 没有修改时间，只能显式声明。
		if cacheableStatic(r.URL.Path) {
			w.Header().Set("Cache-Control", "no-cache, must-revalidate")
		}
		if redirectToLogin(w, r) {
			return
		}
		if serveStaticIcon(w, r, assets, rootID) {
			return
		}
		if serveStaticIndex(w, r, assets, rootID) {
			return
		}
		if serveRetiredEntry(w, r) {
			return
		}
		if distServer != nil && distAssets != nil && strings.HasPrefix(r.URL.Path, "/assets/") {
			rel := strings.TrimPrefix(r.URL.Path, "/assets/")
			if st, err := fs.Stat(distAssets, rel); err == nil {
				if st.IsDir() {
					// 目录请求（含 /assets/ 本身）禁止交给 FileServer 列举文件名。
					http.NotFound(w, r)
					return
				}
				// 打包资产也走内容 ETag：embed.FS 没有修改时间，FileServer 自己
				// 不会产生 Last-Modified/ETag，升级后浏览器只能每次整包重传。
				if tag, ok := staticETag(distAssets, rootID+"-dist", rel, staticETagCache); ok {
					w.Header().Set("ETag", tag)
					staticCacheChecks.Add(1)
					if ifNoneMatch(r.Header.Get("If-None-Match"), tag) {
						staticCacheNotModified.Add(1)
						w.WriteHeader(http.StatusNotModified)
						return
					}
				}
				distServer.ServeHTTP(w, r)
				return
			}
		}
		if serveStaticWithETagRoot(w, r, sub, rootID) {
			return
		}
		// 静态文件服务禁止目录列举：/dist/ 等嵌入目录不在登录保护路径里，
		// 交给 FileServer 会把目录内的文件名以 HTML 列表公开。
		if staticPathIsDirectory(sub, r.URL.Path) {
			http.NotFound(w, r)
			return
		}
		fileServer.ServeHTTP(w, r)
	}
}

// staticPathIsDirectory 判断请求是否指向静态根内的目录（含以 / 结尾的路径）。
func staticPathIsDirectory(sub fs.FS, urlPath string) bool {
	if strings.HasSuffix(urlPath, "/") {
		return true
	}
	rel, ok := staticRelPath(urlPath)
	if !ok {
		return false
	}
	st, err := fs.Stat(sub, rel)
	return err == nil && st.IsDir()
}

// redirectToLogin 处理「必须登录的页面」：改密未完成、或没有管理员凭据时
// 一律先回登录页。返回 true 表示已经写了跳转，调用方直接结束。
func redirectToLogin(w http.ResponseWriter, r *http.Request) bool {
	// 除登录页外，所有 HTML 页面都要求已登录；将来新增页面默认受保护。
	// JS / CSS / 图标保持公开，登录页本身需要它们才能渲染。
	needsAuth := (filepath.Ext(r.URL.Path) == ".html" && r.URL.Path != "/login.html") ||
		r.URL.Path == "/"
	if !needsAuth {
		return false
	}
	// 内置默认账号的初始密码还没改过：即使飞牛网关已认证，也先回
	// 登录页完成一次改密，改完才能进主界面。
	if store.ConfigMustChangePassword() {
		http.Redirect(w, r, "/login.html", http.StatusFound)
		return true
	}
	// 首次使用必须先走登录/首次设置页。飞牛网关会注入 X-Trim-Userid，
	// IsAuthed 会直接为 true；若只判断登录态，首次打开会绕过设置页
	// 直接进主界面，再自动弹出设置抽屉。这里以「是否已设置管理员
	// 凭据」为准，未设置时即使网关已认证也先跳 login.html。
	if !TokenEnabled() || !IsAuthed(r) {
		http.Redirect(w, r, "/login.html", http.StatusFound)
		return true
	}
	return false
}

// serveStaticIcon 直接吐内置图标；没有这个文件就交回给 FileServer。
// 图标唯一来源是 ui/icon-256.png（FPK 打包用的同一份），前端 dist/index.html
// 用 ./ui-icon.png 当 favicon。
func serveStaticIcon(w http.ResponseWriter, r *http.Request, assets fs.FS, rootID string) bool {
	if r.URL.Path != "/ui-icon.png" {
		return false
	}
	const rel = "ui/icon-256.png"
	tag, ok := staticETag(assets, rootID, rel, staticETagCache)
	if !ok {
		return false
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("ETag", tag)
	staticCacheChecks.Add(1)
	if ifNoneMatch(r.Header.Get("If-None-Match"), tag) {
		staticCacheNotModified.Add(1)
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	b, err := fs.ReadFile(assets, rel)
	if err != nil {
		w.Header().Del("ETag")
		w.Header().Del("Content-Type")
		return false
	}
	_, _ = w.Write(b)
	return true
}

// serveStaticIndex 渲染首页并注入静态资源缓存键。
// 入口页可能被浏览器/网关缓存，按文件内容算 ETag，升级换包后自动失效。
// 单入口 SPA：/ 与 /login.html 返回同一份 web/dist/index.html，由前端按路径
// 渲染主界面或登录页（登录/首次设置/首次改密）；dist 缺失说明二进制打包不完整，直接 404。
func serveStaticIndex(w http.ResponseWriter, r *http.Request, assets fs.FS, rootID string) bool {
	p := r.URL.Path
	if p != "/" && p != "/index.html" && p != "/login.html" {
		return false
	}
	const rel = "web/dist/index.html"
	tag, ok := staticETag(assets, rootID, rel, staticETagCache)
	if !ok {
		http.NotFound(w, r)
		return true
	}
	w.Header().Set("ETag", tag)
	staticCacheChecks.Add(1)
	if ifNoneMatch(r.Header.Get("If-None-Match"), tag) {
		staticCacheNotModified.Add(1)
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	b, err := fs.ReadFile(assets, rel)
	if err != nil {
		w.Header().Del("ETag")
		http.NotFound(w, r)
		return true
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(b)
	return true
}

// serveRetiredEntry 处理已下线的旧入口：老书签/老链接回 410，
// 免得用户看到裸 404 还以为前端坏了。只回一句指向唯一入口，不再说明历史。
func serveRetiredEntry(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/classic.html" && r.URL.Path != "/app.js" && r.URL.Path != "/native/app.mjs" {
		return false
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusGone)
	_, _ = io.WriteString(w, "该入口已下线，请打开站点首页。\n")
	return true
}

// serveStaticWithETagRoot 给静态资源补 304：原生 ES module 入口把前端拆成上百个
// 分段，静态资源又是 no-cache；embed.FS 没有修改时间、FileServer 也不产生
// ETag，每次打开页面都会把这些文件整包重传一遍。内容没变就回 304。
func serveStaticWithETagRoot(w http.ResponseWriter, r *http.Request, sub fs.FS, rootID string) bool {
	if !cacheableStatic(r.URL.Path) {
		return false
	}
	rel, ok := staticRelPath(r.URL.Path)
	if !ok {
		return false
	}
	tag, ok := staticETag(sub, rootID, rel, staticETagCache)
	if !ok {
		return false
	}
	w.Header().Set("ETag", tag)
	staticCacheChecks.Add(1)
	if ifNoneMatch(r.Header.Get("If-None-Match"), tag) {
		staticCacheNotModified.Add(1)
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	return false
}
