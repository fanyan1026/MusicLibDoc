package httpapi

// 静态资源在 embed.FS 上既没有修改时间，也不走 http.ServeContent，所以必须自己给
// ETag：前端已切到原生 ES module，一次首屏要拉上百个分段，每个又都是 no-cache，
// 没有 304 就是每次打开页面把所有分段整包重传一遍。

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func staticTestHandler(t *testing.T) http.Handler {
	t.Helper()
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	stubLibrary(t)
	// 首屏 "/" 要求「已设置管理员凭据」且「不再处于必须改初始密码」：
	// 只关掉改密标记还不够，TokenEnabled 会看 access_token_hash 是否存在。
	if err := store.SaveConfig(core.Obj{
		"username":             "admin",
		"access_token_hash":    "test-hash",
		"must_change_password": false,
	}); err != nil {
		t.Fatalf("写配置失败：%v", err)
	}
	return Handler(fstest.MapFS{
		"web/index.html":             {Data: []byte(`<script type="module" src="native/app.mjs"></script><link href="style.css">`)},
		"web/native/app.mjs":         {Data: []byte(`import "./00-state.esm.js";`)},
		"web/native/00-state.esm.js": {Data: []byte(`export const S = {};`)},
		"web/style.css":              {Data: []byte("body{margin:0}")},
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

func TestStaticESMSegmentsUseETag(t *testing.T) {
	h := staticTestHandler(t)

	first := getStatic(t, h, "/native/app.mjs", "")
	if first.Code != http.StatusOK {
		t.Fatalf("首个请求应 200：%d %s", first.Code, first.Body.String())
	}
	tag := first.Header().Get("ETag")
	if tag == "" {
		t.Fatal("静态分段缺少 ETag，浏览器只能每次整包重传")
	}
	if cc := first.Header().Get("Cache-Control"); cc != "no-cache, must-revalidate" {
		t.Fatalf("Cache-Control = %q，升级后仍要回到服务端验证", cc)
	}

	// 同标签：只回响应头，不回正文。
	second := getStatic(t, h, "/native/app.mjs", tag)
	if second.Code != http.StatusNotModified {
		t.Fatalf("带 If-None-Match 应 304：%d", second.Code)
	}
	if second.Body.Len() != 0 {
		t.Fatalf("304 不应有正文：%d 字节", second.Body.Len())
	}

	// 不同分段必须是不同标签，否则改了某一个分段浏览器仍会用旧的。
	other := getStatic(t, h, "/native/00-state.esm.js", "")
	otherTag := other.Header().Get("ETag")
	if other.Code != http.StatusOK || otherTag == "" {
		t.Fatalf("另一个分段应 200 且有 ETag：%d %q", other.Code, otherTag)
	}
	if otherTag == tag {
		t.Fatal("不同内容的静态文件用了同一个 ETag")
	}

	// 用 A 的标签请求 B：必须给回正文，不能误判 304。
	if stale := getStatic(t, h, "/native/00-state.esm.js", tag); stale.Code != http.StatusOK {
		t.Fatalf("标签不匹配时应 200：%d", stale.Code)
	}

	// 文件不存在时保持 404，ETag 逻辑不能把 404 吞成 304。
	if missing := getStatic(t, h, "/native/nope.mjs", tag); missing.Code != http.StatusNotFound {
		t.Fatalf("不存在的分段应 404：%d", missing.Code)
	}
}

func TestRetiredClassicEntryReturnsGone(t *testing.T) {
	h := staticTestHandler(t)

	for _, path := range []string{"/classic.html", "/app.js"} {
		rec := getStatic(t, h, path, "")
		if rec.Code != http.StatusGone {
			t.Fatalf("%s 应回 410（拼接形态已退场），得到 %d", path, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "首页") {
			t.Fatalf("%s 的 410 正文应指出唯一入口：%q", path, rec.Body.String())
		}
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
	if !strings.Contains(first.Body.String(), "native/app.mjs?v=") {
		t.Fatalf("首页没有给 ES module 入口带版本号：%s", first.Body.String())
	}

	second := getStatic(t, h, "/", tag)
	if second.Code != http.StatusNotModified || second.Body.Len() != 0 {
		t.Fatalf("带 If-None-Match 应 304 且无正文：%d / %d 字节", second.Code, second.Body.Len())
	}
}
