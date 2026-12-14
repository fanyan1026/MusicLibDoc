package httpapi

// 本文件承接静态资源与首页：原来这些逻辑整个嵌在 server.go 的 Handler 里，
// 并且直接捕获 Handler 的局部变量（assets / sub / fileServer / staticTags）。
// 现在改成构造器 newStaticRoot(assets, sub)，返回值仍是普通 handler。

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"net/http"
	"path/filepath"
	"strings"
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// staticETagCache 缓存静态资源内容哈希：静态文件内容在进程内不变，
// ETag 只算一次；键是 embed.FS 内的相对路径。
var staticETagCache sync.Map

func newStaticRoot(assets fs.FS, sub fs.FS) http.HandlerFunc {
	fileServer := http.FileServer(http.FS(sub))
	return func(w http.ResponseWriter, r *http.Request) {
		// 页面/脚本/样式每次启动都重新校验：手机浏览器常把旧版 UI 缓存住，
		// 表现就是「手机端跟不上 Web 端」。embed.FS 没有修改时间，只能显式声明。
		if cacheableStatic(r.URL.Path) {
			w.Header().Set("Cache-Control", "no-cache, must-revalidate")
		}
		if redirectToLogin(w, r) {
			return
		}
		if serveStaticIcon(w, r, assets) {
			return
		}
		if serveStaticIndex(w, r, assets) {
			return
		}
		if serveRetiredEntry(w, r) {
			return
		}
		if serveStaticWithETag(w, r, sub) {
			return
		}
		fileServer.ServeHTTP(w, r)
	}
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
	if store.MustChangePassword(store.LoadConfig()) {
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
func serveStaticIcon(w http.ResponseWriter, r *http.Request, assets fs.FS) bool {
	if r.URL.Path != "/ui-icon.png" {
		return false
	}
	b, err := fs.ReadFile(assets, "ui/ui-icon.png")
	if err != nil {
		return false
	}
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(b)
	return true
}

// serveStaticIndex 渲染首页并注入静态资源缓存键。
// 浏览器/网关（飞牛反代）常把入口脚本与 style.css 缓存住，升级后仍是旧 UI
// （表现为「装了新版、行为没变」）。带上版本号后 URL 随版本变化，必然重新
// 拉取；embed.FS 无修改时间，只能靠 URL 破缓存。版本号不变、但内容变了的
// 补丁版本（如 2.3.14 内迭代），再用入口 native/app.mjs 的短哈希作后缀兜底。
func serveStaticIndex(w http.ResponseWriter, r *http.Request, assets fs.FS) bool {
	if r.URL.Path != "/" && r.URL.Path != "/index.html" {
		return false
	}
	b, err := fs.ReadFile(assets, "web/index.html")
	if err != nil {
		return false
	}
	cacheKey := VERSION
	if js, err := fs.ReadFile(assets, "web/native/app.mjs"); err == nil {
		sum := sha256.Sum256(js)
		cacheKey = VERSION + "-" + hex.EncodeToString(sum[:4])
	}
	// 唯一形态是原生 ES module（入口 native/app.mjs）；拼接形态已退场。
	page := strings.ReplaceAll(string(b), `src="native/app.mjs"`, `src="native/app.mjs?v=`+cacheKey+`"`)
	page = strings.ReplaceAll(page, `href="style.css"`, `href="style.css?v=`+cacheKey+`"`)
	// 页面正文里已经带了版本号与脚本哈希，标签按改写后的正文算。
	pageTag := weakETag(VERSION, "index.html", page)
	w.Header().Set("ETag", pageTag)
	if ifNoneMatch(r.Header.Get("If-None-Match"), pageTag) {
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, page)
	return true
}

// serveRetiredEntry 处理已下线的拼接形态入口：老书签/老链接回 410，
// 免得用户看到裸 404 还以为前端坏了。只回一句指向唯一入口，不再说明历史。
func serveRetiredEntry(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/classic.html" && r.URL.Path != "/app.js" {
		return false
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusGone)
	_, _ = io.WriteString(w, "该入口已下线，请打开站点首页（原生 ES module 入口）。\n")
	return true
}

// serveStaticWithETag 给静态资源补 304：原生 ES module 入口把前端拆成上百个
// 分段，静态资源又是 no-cache；embed.FS 没有修改时间、FileServer 也不产生
// ETag，每次打开页面都会把这些文件整包重传一遍。内容没变就回 304。
func serveStaticWithETag(w http.ResponseWriter, r *http.Request, sub fs.FS) bool {
	if !cacheableStatic(r.URL.Path) {
		return false
	}
	rel, ok := staticRelPath(r.URL.Path)
	if !ok {
		return false
	}
	tag, ok := staticETag(sub, rel, &staticETagCache)
	if !ok {
		return false
	}
	w.Header().Set("ETag", tag)
	if ifNoneMatch(r.Header.Get("If-None-Match"), tag) {
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	return false
}
