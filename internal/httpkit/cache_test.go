package httpkit

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

type cacheCountingJSON struct {
	calls *int32
}

func (c cacheCountingJSON) MarshalJSON() ([]byte, error) {
	atomic.AddInt32(c.calls, 1)
	return []byte(`{"ok":true}`), nil
}

func TestWeakETagAndIfNoneMatch(t *testing.T) {
	a := WeakETag("library", "7", "u")
	if b := WeakETag("library", "7", "u"); a != b {
		t.Fatalf("相同输入标签不稳定：%s vs %s", a, b)
	}
	if !strings.HasPrefix(a, `W/"`) || !strings.HasSuffix(a, `"`) {
		t.Fatalf("弱 ETag 格式不对：%s", a)
	}
	if a == WeakETag("library", "8", "u") || a == WeakETag("library", "7", "v") {
		t.Fatal("维度变化后 ETag 不应相同")
	}
	// 网关可能把条件头改写成 "*"：不能误判命中，否则会回 304 让浏览器
	// 继续使用旧缓存；列表里带具体标签时仍应命中。
	if IfNoneMatch("*", a) || IfNoneMatch(`W/"x", *`, a) {
		t.Fatal("通配符不应命中")
	}
	if !IfNoneMatch(a, a) || !IfNoneMatch(strings.TrimPrefix(a, "W/"), a) {
		t.Fatal("强/弱标签应弱比较命中")
	}
	if !IfNoneMatch(`"other", `+a, a) {
		t.Fatal("逗号列表中的标签应命中")
	}
}

func TestJSONBodyLRUEvictsOldest(t *testing.T) {
	c := newJSONBodyLRU(2)
	c.put("a", []byte("1"), "ta")
	c.put("b", []byte("2"), "tb")
	if _, _, ok := c.get("a"); !ok {
		t.Fatal("a 应在缓存中")
	}
	c.put("c", []byte("3"), "tc")
	if _, _, ok := c.get("b"); ok {
		t.Fatal("最久未使用的 b 应被淘汰")
	}
	if c.len() != 2 {
		t.Fatalf("缓存容量应保持 2，实际 %d", c.len())
	}
}

func TestWriteJSONCacheableSkipsReencodeOn304(t *testing.T) {
	var calls int32
	raw := NewCacheKey("httpkit-cache-test", "1", "u")
	first := httptest.NewRecorder()
	WriteJSONCacheable(first, httptest.NewRequest("GET", "/api/test", nil), 200, cacheCountingJSON{calls: &calls}, raw)
	tag := first.Result().Header.Get("ETag")
	if first.Result().StatusCode != 200 || tag == "" || atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("首次请求应编码一次并返回 ETag：status=%d tag=%q calls=%d", first.Result().StatusCode, tag, calls)
	}
	if cc := first.Result().Header.Get("Cache-Control"); cc != cachePrivateNoCache {
		t.Fatalf("Cache-Control 应为 %q，实际 %q", cachePrivateNoCache, cc)
	}
	second := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/test", nil)
	req.Header.Set("If-None-Match", tag)
	WriteJSONCacheable(second, req, 200, cacheCountingJSON{calls: &calls}, raw)
	if second.Result().StatusCode != http.StatusNotModified || second.Body.Len() != 0 {
		t.Fatalf("条件命中应返回空正文 304，得到 %d / %d 字节", second.Result().StatusCode, second.Body.Len())
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("304 不应重新编码，实际编码 %d 次", got)
	}
	// 空标签退化：不设置 ETag，Cache-Control 为 no-store。
	empty := httptest.NewRecorder()
	WriteJSONCacheable(empty, httptest.NewRequest("GET", "/x", nil), 200, map[string]any{}, CacheKey{})
	if empty.Result().Header.Get("ETag") != "" || empty.Result().Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("空标签应退回普通 no-store 响应：ETag=%q Cache-Control=%q",
			empty.Result().Header.Get("ETag"), empty.Result().Header.Get("Cache-Control"))
	}
}

func TestCacheKeyRequiresNamespaceAndIsolatesViews(t *testing.T) {
	if NewCacheKey("", "1").Valid() || NewCacheKey("   ", "1").Valid() {
		t.Fatal("空命名空间不应产生有效缓存键")
	}
	a := NewCacheKey("library", "rev1", "viewer")
	b := NewCacheKey("tracks", "rev1", "viewer")
	if !a.Valid() || !b.Valid() || a == b || a.bodyKey() == b.bodyKey() {
		t.Fatalf("不同命名空间不应共用缓存键：%+v %+v", a, b)
	}
	if c := NewCacheKey("library", "rev2", "viewer"); a == c {
		t.Fatal("维度变化后缓存键应变化")
	}
}

func TestCacheStatsCount304(t *testing.T) {
	before := CacheStatsSnapshot()
	var calls int32
	raw := NewCacheKey("httpkit-cache-stats", "1", "u")
	first := httptest.NewRecorder()
	WriteJSONCacheable(first, httptest.NewRequest("GET", "/api/stats", nil), 200, cacheCountingJSON{calls: &calls}, raw)
	tag := first.Result().Header.Get("ETag")
	second := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/stats", nil)
	req.Header.Set("If-None-Match", tag)
	WriteJSONCacheable(second, req, 200, cacheCountingJSON{calls: &calls}, raw)
	after := CacheStatsSnapshot()
	if after.Checks < before.Checks+2 || after.NotModified < before.NotModified+1 {
		t.Fatalf("stats delta mismatch: before=%+v after=%+v", before, after)
	}
}
