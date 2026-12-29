package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
)

const cachePrivateNoCache = "private, no-cache"

func TestWeakETagStableAndDistinct(t *testing.T) {
	a1 := weakETag("library", "7", "u")
	a2 := weakETag("library", "7", "u")
	if a1 != a2 {
		t.Fatalf("同一输入应得到同一标签：%s vs %s", a1, a2)
	}
	if !strings.HasPrefix(a1, `W/"`) || !strings.HasSuffix(a1, `"`) {
		t.Fatalf("标签格式应为 W/\"...\"：%s", a1)
	}
	cases := []string{
		weakETag("library", "8", "u"),  // 版本变了
		weakETag("library", "7", "v"),  // 身份变了
		weakETag("tracks", "7", "u"),   // 视图变了
		weakETag("library", "7", "uu"), // 拼接边界不同，不应撞
	}
	seen := map[string]bool{a1: true}
	for _, c := range cases {
		if seen[c] {
			t.Fatalf("不同输入产生了相同标签：%s", c)
		}
		seen[c] = true
	}
}

func TestIfNoneMatch(t *testing.T) {
	tag := weakETag("library", "7", "u")
	cases := []struct {
		header string
		want   bool
	}{
		{"", false},
		{tag, true},
		{strings.TrimPrefix(tag, "W/"), true}, // 强标签也能弱比较命中
		{`"abc", ` + tag, true},               // 列表里的某一项
		{`W/"abc",W/"def"`, false},
		{"*", false},              // 通配不命中：网关改写为 * 时宁可回完整响应
		{`W/"x", *`, false},       // 列表里只有通配
		{`W/"x", ` + tag, true},   // 列表里有具体标签就命中
		{`  ` + tag + `  `, true}, // 前后空白
	}
	for _, c := range cases {
		if got := ifNoneMatch(c.header, tag); got != c.want {
			t.Fatalf("ifNoneMatch(%q) = %v，期望 %v", c.header, got, c.want)
		}
	}
}

func TestWriteJSONCacheable304(t *testing.T) {
	raw := weakETag("library", "7", "u")
	body, _ := encodeJSONBody(map[string]any{"ok": true})
	// 实际下发的标签 = 调用方维度 + 正文摘要：正文变化后标签必须跟着变。
	tag := weakETag(raw, httpkit.ContentTag(body))

	// 首次请求：200 + ETag + no-cache
	w := httptest.NewRecorder()
	httpkit.WriteJSONCacheable(w, httptest.NewRequest("GET", "/api/library", nil), 200, map[string]any{"ok": true}, raw)
	res := w.Result()
	if res.StatusCode != 200 {
		t.Fatalf("首次请求应为 200，得到 %d", res.StatusCode)
	}
	if res.Header.Get("ETag") != tag {
		t.Fatalf("缺少 ETag：%q", res.Header.Get("ETag"))
	}
	if cc := res.Header.Get("Cache-Control"); cc != cachePrivateNoCache {
		t.Fatalf("Cache-Control 应为 %q，得到 %q", cachePrivateNoCache, cc)
	}
	vary := strings.Join(res.Header.Values("Vary"), ",")
	for _, dim := range []string{"Cookie", "X-Trim-Userid", "X-Trim-Isadmin"} {
		if !strings.Contains(vary, dim) {
			t.Fatalf("Vary 缺少 %s，共享缓存可能把访客视图串给管理员：%q", dim, vary)
		}
	}
	if !strings.Contains(res.Header.Get("Cache-Control"), "private") {
		t.Fatal("Cache-Control 必须带 private，共享缓存不得落盘身份相关视图")
	}
	if body := w.Body.String(); !strings.Contains(body, `"ok":true`) {
		t.Fatalf("响应体缺失：%s", body)
	}

	// 条件请求命中：304、无响应体、仍带 ETag
	w2 := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/library", nil)
	req.Header.Set("If-None-Match", tag)
	httpkit.WriteJSONCacheable(w2, req, 200, map[string]any{"ok": true}, raw)
	res2 := w2.Result()
	if res2.StatusCode != http.StatusNotModified {
		t.Fatalf("命中时应返回 304，得到 %d", res2.StatusCode)
	}
	if w2.Body.Len() != 0 {
		t.Fatalf("304 不应带响应体，得到 %d 字节", w2.Body.Len())
	}
	if res2.Header.Get("ETag") != tag {
		t.Fatal("304 也应回带 ETag")
	}

	// 标签不匹配：照常 200
	w3 := httptest.NewRecorder()
	req3 := httptest.NewRequest("GET", "/api/library", nil)
	req3.Header.Set("If-None-Match", `W/"stale"`)
	httpkit.WriteJSONCacheable(w3, req3, 200, map[string]any{"ok": true}, raw)
	if w3.Result().StatusCode != 200 {
		t.Fatalf("标签不匹配应返回 200，得到 %d", w3.Result().StatusCode)
	}

	// 空标签退化：不带 ETag，避免出现「所有响应同一个空标签」的伪缓存
	w4 := httptest.NewRecorder()
	httpkit.WriteJSONCacheable(w4, httptest.NewRequest("GET", "/x", nil), 200, map[string]any{}, "")
	if w4.Result().Header.Get("ETag") != "" {
		t.Fatal("空标签不应设置 ETag")
	}
	if cc := w4.Result().Header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("空标签应退回 no-store，得到 %q", cc)
	}
}

type countingJSON struct {
	calls *int32
}

func (c countingJSON) MarshalJSON() ([]byte, error) {
	atomic.AddInt32(c.calls, 1)
	return []byte(`{"ok":true}`), nil
}

func TestWriteJSONCacheableSkipsReencodeOn304(t *testing.T) {
	var calls int32
	raw := weakETag("cached-test", "1", "u")
	first := httptest.NewRecorder()
	httpkit.WriteJSONCacheable(first, httptest.NewRequest("GET", "/api/cached-test", nil), 200, countingJSON{calls: &calls}, raw)
	tag := first.Result().Header.Get("ETag")
	if tag == "" || atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("首次请求应编码一次并返回 ETag：tag=%q calls=%d", tag, calls)
	}
	second := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/cached-test", nil)
	req.Header.Set("If-None-Match", tag)
	httpkit.WriteJSONCacheable(second, req, 200, countingJSON{calls: &calls}, raw)
	if second.Result().StatusCode != http.StatusNotModified {
		t.Fatalf("第二次条件请求应返回 304，得到 %d", second.Result().StatusCode)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("304 不应重新编码正文，实际编码 %d 次", got)
	}
	if second.Result().Header.Get("ETag") != tag {
		t.Fatal("304 应回带缓存中的 ETag")
	}
	// 标签维度变化（曲库版本/身份/视图）必须重新编码并产生新标签。
	third := httptest.NewRecorder()
	raw2 := weakETag("cached-test", "2", "u")
	httpkit.WriteJSONCacheable(third, httptest.NewRequest("GET", "/api/cached-test", nil), 200, countingJSON{calls: &calls}, raw2)
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("标签变化后应重新编码，实际编码 %d 次", got)
	}
	if third.Result().Header.Get("ETag") == tag {
		t.Fatal("内容维度变化后 ETag 应变化")
	}
}

func TestWriteJSONPlainStillNoStore(t *testing.T) {
	// 普通接口（含写操作）必须保持不可缓存，避免 304 掩盖一次真实写入。
	w := httptest.NewRecorder()
	WriteJSON(w, 200, map[string]any{"ok": true})
	if cc := w.Result().Header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("WriteJSON 必须保持 no-store，得到 %q", cc)
	}
}
