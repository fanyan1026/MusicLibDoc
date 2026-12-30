package httpapi

// 接口层参数校验的契约测试。
//
// 浏览器/脚本传错参数时必须拿到「结构化 4xx + 稳定 code」，而不是 200 空结果或
// 500 堆栈：前端要靠 code 本地化提示，运维要靠 code 区分「参数错了」和「服务挂了」。

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// stubLibrary 用空曲库视图替换装配层注入的构建器：scan 包默认构建器依赖
// main 注入的目录状态，单测里直接用空视图。
func stubLibrary(t *testing.T) {
	t.Helper()
	old := store.LibraryCache().SetLibraryBuilder(nil)
	store.LibraryCache().SetLibraryBuilder(func() store.LibraryPayload { return store.LibraryPayload{} })
	store.LibraryCache().Reset()
	t.Cleanup(func() {
		store.LibraryCache().SetLibraryBuilder(old)
		store.LibraryCache().Reset()
	})
}

// newAdminRequest 构造「飞牛网关管理员」请求：与线上网关路径一致，
// 不需要先走一次登录。写请求统一带 JSON Content-Type，否则会被 CSRF 拦截抢先拒绝。
func newAdminRequest(method, path, body string) *http.Request {
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Trim-Userid", "1000")
	r.Header.Set("X-Trim-Isadmin", "1")
	return r.WithContext(context.WithValue(r.Context(), gatewayCtxKey{}, true))
}

func serveAdmin(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec, newAdminRequest(method, path, body))
	return rec
}

// decodeErrCode 取出错误响应里的 code，并校验响应确实是 JSON 错误结构。
func decodeErrCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("错误响应应为 JSON，实际 %q（%v）", rec.Body.String(), err)
	}
	if body["ok"] != false {
		t.Fatalf("错误响应必须 ok=false：%v", body)
	}
	code, _ := body["code"].(string)
	if code == "" {
		t.Fatalf("错误响应必须带 code：%v", body)
	}
	return code
}

// 缺 id 的曲目类接口：按「查不到」回 404 + code，不能 200 空对象。
func TestTrackEndpointsRejectMissingID(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	stubLibrary(t)

	for _, path := range []string{"/api/track", "/api/preview", "/api/lyrics", "/api/audio"} {
		rec := serveAdmin(t, http.MethodGet, path, "")
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s 缺 id 应 404，实际 %d：%s", path, rec.Code, rec.Body.String())
			continue
		}
		if code := decodeErrCode(t, rec); code != "track_not_found" {
			t.Errorf("GET %s 的 code=%q，应为 track_not_found", path, code)
		}
	}

	// 专辑补拉接口是纯参数校验：缺 id 必须 400 + missing_id。
	rec := serveAdmin(t, http.MethodGet, "/api/library/album", "")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("缺 id 应 400，实际 %d", rec.Code)
	}
	if code := decodeErrCode(t, rec); code != "missing_id" {
		t.Fatalf("缺 id 的 code=%q", code)
	}

	// 封面接口的历史契约是纯 404（图片请求，前端只看状态码）。
	for _, path := range []string{"/api/cover", "/api/track/cover"} {
		rec := serveAdmin(t, http.MethodGet, path, "")
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s 缺参数应 404，实际 %d", path, rec.Code)
		}
	}
}

// 写接口缺参数：必须 4xx 且带 code。
func TestWriteEndpointsRejectBadInput(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	stubLibrary(t)

	cases := []string{
		"/api/job/cancel", "/api/job/retry", "/api/track/flag", "/api/track/flag-batch",
		"/api/album/name", "/api/album/unmatch", "/api/album/meta/edit",
		"/api/tracks/tags/edit", "/api/organize/one", "/api/organize/tags",
		"/api/organize/tags/batch", "/api/intake/mark", "/api/intake/move",
		"/api/intake/revert", "/api/intake/forget", "/api/artist-regions/manual",
		"/api/artist-regions/forget", "/api/cue/tag", "/api/cue/split",
		"/api/albums/resolve", "/api/lrc/save", "/api/lrc/offset",
		"/api/candidates/save",
	}
	for _, path := range cases {
		rec := serveAdmin(t, http.MethodPost, path, "{}")
		if rec.Code < 400 || rec.Code >= 500 {
			t.Errorf("POST %s 缺参数应 4xx，实际 %d：%s", path, rec.Code, rec.Body.String())
			continue
		}
		decodeErrCode(t, rec)
	}
}

// 非法 JSON 与超大请求体必须被统一拒绝：这是「body 解析失败」的两个入口。
func TestBodyParsingFailures(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	stubLibrary(t)

	bad := serveAdmin(t, http.MethodPost, "/api/track/flag", "{not json")
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("非法 JSON 应 400，实际 %d：%s", bad.Code, bad.Body.String())
	}
	if code := decodeErrCode(t, bad); code != "body_invalid_json" {
		t.Fatalf("非法 JSON 的 code=%q，应为 body_invalid_json", code)
	}

	// 空 body 视为空对象：由参数校验负责报缺参数，不能报「JSON 非法」。
	empty := serveAdmin(t, http.MethodPost, "/api/track/flag", "")
	if empty.Code < 400 || empty.Code >= 500 {
		t.Fatalf("空 body 应 4xx，实际 %d：%s", empty.Code, empty.Body.String())
	}
	if code := decodeErrCode(t, empty); code == "body_invalid_json" {
		t.Fatal("空 body 不应被当成非法 JSON")
	}

	// 超过上限一律 413，避免把内存读爆。
	huge := strings.Repeat("a", MaxRequestBodyBytes+1024)
	big := serveAdmin(t, http.MethodPost, "/api/track/flag", `{"x":"`+huge+`"}`)
	if big.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("超大请求体应 413，实际 %d：%s", big.Code, big.Body.String())
	}
	if code := decodeErrCode(t, big); code != "body_too_large" {
		t.Fatalf("超大请求体的 code=%q，应为 body_too_large", code)
	}
}

// 未登录/只读访客：读接口 401，写接口 403。
func TestUnauthenticatedAndViewerRejected(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	stubLibrary(t)
	h := Handler(fstest.MapFS{})

	anon := httptest.NewRequest(http.MethodGet, "/api/status", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, anon)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("未登录读接口应 401，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if code := decodeErrCode(t, rec); code != "first_setup_required" {
		t.Fatalf("未设置口令时应提示首次设置，实际 %q", code)
	}

	viewer := httptest.NewRequest(http.MethodPost, "/api/scan", bytes.NewReader([]byte("{}")))
	viewer.Header.Set("Content-Type", "application/json")
	viewer.Header.Set("X-Trim-Userid", "2000")
	viewer = viewer.WithContext(context.WithValue(viewer.Context(), gatewayCtxKey{}, true))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, viewer)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("只读访客写接口应 403，实际 %d：%s", rec.Code, rec.Body.String())
	}
	if code := decodeErrCode(t, rec); code != "viewer_forbidden" {
		t.Fatalf("访客写接口的 code=%q，应为 viewer_forbidden", code)
	}
}

// 只读接口的成功分支：状态/曲库/缓存/源开关都必须返回 200 且结构完整，
// 曲库接口还要给出可复用的 ETag（304 才省得下整包传输）。
func TestReadEndpointsSucceed(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	stubLibrary(t)

	for _, path := range []string{
		"/api/status", "/api/library", "/api/jobs", "/api/cache", "/api/sources",
		"/api/artist-regions", "/api/library/top-dirs", "/api/dirprobe", "/api/cover/gc/status",
	} {
		rec := serveAdmin(t, http.MethodGet, path, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s 应 200，实际 %d：%s", path, rec.Code, rec.Body.String())
		}
		var body map[string]interface{}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("GET %s 应返回 JSON：%v", path, err)
		}
	}

	// 空曲库时专辑补拉要明确 404，而不是返回空专辑。
	rec := serveAdmin(t, http.MethodGet, "/api/library/album?id=nope", "")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("不存在的专辑应 404，实际 %d", rec.Code)
	}
	if code := decodeErrCode(t, rec); code != "album_not_found" {
		t.Fatalf("不存在的专辑 code=%q", code)
	}

	lib := serveAdmin(t, http.MethodGet, "/api/library", "")
	etag := lib.Header().Get("ETag")
	if etag == "" {
		t.Fatal("/api/library 应带 ETag")
	}
	if got := lib.Header().Get("Cache-Control"); got != cachePrivateNoCache {
		t.Fatalf("曲库接口的 Cache-Control=%q", got)
	}
	// 带上 If-None-Match 必须拿到 304 且无正文。
	req := newAdminRequest(http.MethodGet, "/api/library", "")
	req.Header.Set("If-None-Match", etag)
	rec2 := httptest.NewRecorder()
	Handler(fstest.MapFS{}).ServeHTTP(rec2, req)
	if rec2.Code != http.StatusNotModified || rec2.Body.Len() != 0 {
		t.Fatalf("ETag 命中应 304 且无正文，实际 %d/%d", rec2.Code, rec2.Body.Len())
	}

	// skeleton=1 只下发专辑骨架；compact=1 是进一步精简版，但仍然 200 且 ETag 独立。
	skel := serveAdmin(t, http.MethodGet, "/api/library?skeleton=1", "")
	if skel.Code != http.StatusOK {
		t.Fatalf("骨架视图应 200，实际 %d", skel.Code)
	}
	compact := serveAdmin(t, http.MethodGet, "/api/library?skeleton=1&compact=1", "")
	if compact.Code != http.StatusOK {
		t.Fatalf("compact 骨架视图应 200，实际 %d：%s", compact.Code, compact.Body.String())
	}
	if skel.Header().Get("ETag") == compact.Header().Get("ETag") {
		t.Fatal("普通骨架与 compact 骨架的 ETag 不能相同")
	}
}

// 诊断接口在缺参数时给出可读的「缺什么」，而不是 500；空曲库下封面诊断给出统计文本。
func TestDiagEndpointsExplainMissingInput(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	stubLibrary(t)

	rec := serveAdmin(t, http.MethodGet, "/api/diag/audio", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("/api/diag/audio 缺 track_id 应 200 + 说明，实际 %d", rec.Code)
	}
	var audio map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &audio); err != nil {
		t.Fatalf("/api/diag/audio 应返回 JSON：%v", err)
	}
	if audio["step"] != "track_missing" {
		t.Fatalf("step=%v，应为 track_missing", audio["step"])
	}

	rec = serveAdmin(t, http.MethodGet, "/api/diag/cover", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "tracks total") {
		t.Fatalf("/api/diag/cover 应返回统计文本，实际 %d：%q", rec.Code, rec.Body.String())
	}
}

// 只允许 POST 的接口被 GET 访问时必须 405 + method 相关 code。
func TestPostOnlyEndpointsRejectGet(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	stubLibrary(t)

	for _, path := range []string{"/api/cover/gc", "/api/cache/clear"} {
		rec := serveAdmin(t, http.MethodGet, path, "")
		if rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("GET %s 应 405，实际 %d：%s", path, rec.Code, rec.Body.String())
			continue
		}
		decodeErrCode(t, rec)
	}
}
