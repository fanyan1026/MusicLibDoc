package httpapi

// 静态资源在 embed.FS 上既没有修改时间，也不走 http.ServeContent，所以必须自己给
// ETag：新版前端是 Vite 单入口 + 少量打包资产，首页与入口脚本都是 no-cache，
// 没有 304 就是每次打开页面都把这些文件整包重传一遍。

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func staticTestHandler(t *testing.T) http.Handler {
	t.Helper()
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	stubLibrary(t)
	// 首屏 "/" 要求「已设置管理员凭据」且「不再处于必须改初始密码」：
	// 只关掉改密标记还不够，TokenEnabled 会看 access_token_hash 是否存在。
	if err := store.SaveConfig(map[string]any{
		"username":             "admin",
		"access_token_hash":    "test-hash",
		"must_change_password": false,
	}); err != nil {
		t.Fatalf("写配置失败：%v", err)
	}
	return Handler(fstest.MapFS{
		"web/dist/index.html":          {Data: []byte(`<script type="module" crossorigin src="./assets/index-a1.js"></script>`)},
		"web/dist/assets/index-a1.js":  {Data: []byte(`console.log("a1");`)},
		"web/dist/assets/index-a1.css": {Data: []byte("body{margin:0}")},
		"web/dist/assets/sub/keep.txt": {Data: []byte("secret-list-entry")},
		"ui/icon-256.png":              {Data: []byte("\x89PNG")},
	})
}

func getStatic(t *testing.T, h http.Handler, path, ifNoneMatch string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := newAdminRequest(http.MethodGet, path, "")
	if ifNoneMatch != "" {
		req.Header.Set("If-None-Match", ifNoneMatch)
	}
	h.ServeHTTP(rec, req)
	return rec
}

func TestStaticDirectoryListingIsNotFound(t *testing.T) {
	h := staticTestHandler(t)
	for _, p := range []string{"/dist/", "/dist", "/dist/assets/", "/assets/", "/assets/sub/"} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, p, nil)
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s 应返回 404，不能公开目录列表：%d %s", p, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "index-a1") || strings.Contains(strings.ToLower(rec.Body.String()), "<pre>") {
			t.Fatalf("%s 返回了目录内容：%q", p, rec.Body.String())
		}
	}
}

func TestStaticAssetsUseETag(t *testing.T) {
	h := staticTestHandler(t)

	first := getStatic(t, h, "/assets/index-a1.js", "")
	if first.Code != http.StatusOK {
		t.Fatalf("首个请求应 200：%d %s", first.Code, first.Body.String())
	}
	tag := first.Header().Get("ETag")
	if tag == "" {
		t.Fatal("静态资产缺少 ETag，浏览器只能每次整包重传")
	}
	if cc := first.Header().Get("Cache-Control"); cc != "no-cache, must-revalidate" {
		t.Fatalf("Cache-Control = %q，升级后仍要回到服务端验证", cc)
	}

	// 同标签：只回响应头，不回正文。
	second := getStatic(t, h, "/assets/index-a1.js", tag)
	if second.Code != http.StatusNotModified {
		t.Fatalf("带 If-None-Match 应 304：%d", second.Code)
	}
	if second.Body.Len() != 0 {
		t.Fatalf("304 不应有正文：%d 字节", second.Body.Len())
	}

	// 不同内容必须是不同标签，否则换包后浏览器仍用旧文件。
	other := getStatic(t, h, "/assets/index-a1.css", "")
	otherTag := other.Header().Get("ETag")
	if other.Code != http.StatusOK || otherTag == "" {
		t.Fatalf("另一个资产应 200 且有 ETag：%d %q", other.Code, otherTag)
	}
	if otherTag == tag {
		t.Fatal("不同内容的静态文件用了同一个 ETag")
	}

	// 用 A 的标签请求 B：必须给回正文，不能误判 304。
	if stale := getStatic(t, h, "/assets/index-a1.css", tag); stale.Code != http.StatusOK {
		t.Fatalf("标签不匹配时应 200：%d", stale.Code)
	}

	// 文件不存在时保持 404，ETag 逻辑不能把 404 吞成 304。
	if missing := getStatic(t, h, "/assets/nope.js", tag); missing.Code != http.StatusNotFound {
		t.Fatalf("不存在的资产应 404：%d", missing.Code)
	}
}

func TestStaticIndexAndIconUseETag(t *testing.T) {
	h := staticTestHandler(t)
	for _, p := range []string{"/", "/login.html", "/ui-icon.png"} {
		first := getStatic(t, h, p, "")
		if first.Code != http.StatusOK {
			t.Fatalf("%s 首个请求应 200：%d %s", p, first.Code, first.Body.String())
		}
		tag := first.Header().Get("ETag")
		if tag == "" {
			t.Fatalf("%s 缺少 ETag", p)
		}
		if p == "/ui-icon.png" && first.Header().Get("Content-Type") != "image/png" {
			t.Fatalf("图标 Content-Type 异常：%q", first.Header().Get("Content-Type"))
		}
		second := getStatic(t, h, p, tag)
		if second.Code != http.StatusNotModified {
			t.Fatalf("%s 带 If-None-Match 应 304：%d", p, second.Code)
		}
		if second.Body.Len() != 0 {
			t.Fatalf("%s 的 304 不应有正文：%d 字节", p, second.Body.Len())
		}
		if second.Header().Get("ETag") != tag {
			t.Fatalf("%s 的 304 应回带 ETag", p)
		}
	}
}

func TestRetiredClassicEntryReturnsGone(t *testing.T) {
	h := staticTestHandler(t)

	for _, path := range []string{"/classic.html", "/app.js", "/native/app.mjs"} {
		rec := getStatic(t, h, path, "")
		if rec.Code != http.StatusGone {
			t.Fatalf("%s 应回 410（旧前端入口已删除），得到 %d", path, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "首页") {
			t.Fatalf("%s 的 410 正文应指出唯一入口：%q", path, rec.Body.String())
		}
	}
}

// 静态 ETag 缓存必须有界、只缓存成功读取，并且把静态根身份编进 key：
// 两个根下同路径但内容不同的文件不能共用同一个标签。
func TestStaticETagCacheIsBoundedAndRootScoped(t *testing.T) {
	assets := fstest.MapFS{
		"web/dist/assets/app.js": {Data: []byte("root-a")},
	}
	otherRoot := fstest.MapFS{
		"web/dist/assets/app.js": {Data: []byte("root-b")},
	}
	cache := newStaticETagLRU(2)
	tagA, ok := staticETag(assets, "root-1", "web/dist/assets/app.js", cache)
	if !ok || tagA == "" {
		t.Fatal("应能读到静态文件并生成 ETag")
	}
	// 读失败不写缓存。
	if _, ok := staticETag(assets, "root-1", "web/dist/assets/missing.js", cache); ok {
		t.Fatal("不存在的静态文件不应返回 ETag")
	}
	if cache.len() != 1 {
		t.Fatalf("读失败不应写入缓存，当前条目 %d", cache.len())
	}
	// 同一路径挂在另一个静态根下必须重新计算，不能命中旧根的标签。
	tagB, ok := staticETag(otherRoot, "root-2", "web/dist/assets/app.js", cache)
	if !ok || tagB == "" {
		t.Fatal("第二个静态根应能生成 ETag")
	}
	if tagA == tagB {
		t.Fatal("不同静态根下同路径但内容不同的文件应得到不同 ETag")
	}
	if cache.len() != 2 {
		t.Fatalf("两个静态根应各自缓存一条，当前条目 %d", cache.len())
	}
	// 超过容量后淘汰最久未使用的条目。
	cache.put("k1", "t1")
	cache.put("k2", "t2")
	cache.put("k3", "t3")
	if cache.len() != 2 {
		t.Fatalf("LRU 应保持有界，当前条目 %d", cache.len())
	}
	if _, hit := cache.get("k1"); hit {
		t.Fatal("最久未使用的条目应被淘汰")
	}
	if tag, hit := cache.get("k3"); !hit || tag != "t3" {
		t.Fatalf("最近写入的条目应保留：%q %v", tag, hit)
	}
}

func TestIndexPageUsesETag(t *testing.T) {
	h := staticTestHandler(t)

	first := getStatic(t, h, "/", "")
	if first.Code != http.StatusOK {
		t.Fatalf("首页应 200：%d %s", first.Code, first.Body.String())
	}
	tag := first.Header().Get("ETag")
	if tag == "" {
		t.Fatal("首页缺少 ETag")
	}
	if !strings.Contains(first.Body.String(), "./assets/index-a1.js") {
		t.Fatalf("首页没有指向打包资产：%s", first.Body.String())
	}

	second := getStatic(t, h, "/", tag)
	if second.Code != http.StatusNotModified || second.Body.Len() != 0 {
		t.Fatalf("带 If-None-Match 应 304 且无正文：%d / %d 字节", second.Code, second.Body.Len())
	}
}

func TestStaticCacheStatsCount304(t *testing.T) {
	h := staticTestHandler(t)
	before := StaticCacheStatsSnapshot()
	first := getStatic(t, h, "/assets/index-a1.js", "")
	tag := first.Header().Get("ETag")
	second := getStatic(t, h, "/assets/index-a1.js", tag)
	after := StaticCacheStatsSnapshot()
	if second.Code != http.StatusNotModified {
		t.Fatalf("expected 304, got %d", second.Code)
	}
	if after.Checks < before.Checks+2 || after.NotModified < before.NotModified+1 {
		t.Fatalf("static stats delta mismatch: before=%+v after=%+v", before, after)
	}
}
