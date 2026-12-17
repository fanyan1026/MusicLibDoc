package jobs

import (
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func resetPreviewCache(t *testing.T) {
	t.Helper()
	previewCache.Lock()
	previewCache.m = map[string]previewCacheEntry{}
	previewCache.Unlock()
}

// 同一专辑、同一 forceAll、同一数据版本应命中缓存；平台开关变化应失效。
func TestPreviewCacheKeyAndHit(t *testing.T) {
	resetPreviewCache(t)
	cfg := core.Obj{"providers": core.Obj{"lrclib": true, "netease": true}}
	k := previewCacheKey("al1", false, cfg)
	if k != previewCacheKey("al1", false, core.Obj{"providers": core.Obj{"lrclib": true, "netease": true}}) {
		t.Fatal("同样的键参数应生成相同键")
	}
	if k == previewCacheKey("al1", true, cfg) {
		t.Fatal("forceAll 不同应换键")
	}
	if k == previewCacheKey("al2", false, cfg) {
		t.Fatal("专辑不同应换键")
	}
	off := core.Obj{"providers": core.Obj{"lrclib": true, "netease": false}}
	if k == previewCacheKey("al1", false, off) {
		t.Fatal("平台开关变化应换键")
	}

	val := core.Obj{"ok": true, "items": []interface{}{core.Obj{"id": "x"}}}
	previewCachePut(k, val)
	got, ok := previewCacheGet(k)
	if !ok {
		t.Fatal("写入后应命中")
	}
	items, _ := got["items"].([]interface{})
	if len(items) != 1 {
		t.Fatalf("缓存内容被破坏：%v", got["items"])
	}
	// 返回的是深拷贝：调用方改返回值不应污染缓存。
	items[0].(core.Obj)["id"] = "changed"
	again, _ := previewCacheGet(k)
	if core.Str(again["items"].([]interface{})[0].(core.Obj)["id"]) != "x" {
		t.Fatal("缓存应返回深拷贝")
	}
}

// 过期项应失效。
func TestPreviewCacheExpiry(t *testing.T) {
	resetPreviewCache(t)
	k := "exp|k"
	previewCachePut(k, core.Obj{"ok": true})
	previewCache.Lock()
	e := previewCache.m[k]
	e.at = time.Now().Add(-2 * previewCacheTTL)
	previewCache.m[k] = e
	previewCache.Unlock()
	if _, ok := previewCacheGet(k); ok {
		t.Fatal("过期项不应命中")
	}
}
