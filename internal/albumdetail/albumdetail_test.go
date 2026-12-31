package albumdetail

import (
	"context"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/provider"
)

func TestAlbumDetailCacheEvictsLRUNotWholeTable(t *testing.T) {
	AlbumDetailCacheMu.Lock()
	oldCache := AlbumDetailCache
	oldSeq := albumDetailSeq
	oldClock := albumDetailClock
	oldFlys := albumDetailFlys
	AlbumDetailCache = map[string]AlbumDetailHit{}
	albumDetailSeq = map[string]uint64{}
	albumDetailClock = 0
	albumDetailFlys = map[string]*albumDetailFlight{}
	AlbumDetailCacheMu.Unlock()
	t.Cleanup(func() {
		AlbumDetailCacheMu.Lock()
		AlbumDetailCache, albumDetailSeq, albumDetailClock, albumDetailFlys = oldCache, oldSeq, oldClock, oldFlys
		AlbumDetailCacheMu.Unlock()
	})

	AlbumDetailCacheMu.Lock()
	for i := 0; i < albumDetailCacheMax; i++ {
		k := "key-" + string(rune('A'+i%26)) + string(rune('0'+i/26))
		albumDetailPutLocked(k, AlbumDetailHit{At: time.Now(), Det: &core.AlbumDetail{Name: k}})
	}
	// 访问最早写入的条目，使其成为最近使用；再插入一条只淘汰最久未用的一条。
	first := "key-A0"
	if _, ok := AlbumDetailCache[first]; !ok {
		t.Fatalf("前置条目缺失：%s", first)
	}
	albumDetailTouchLocked(first)
	albumDetailPutLocked("new-key", AlbumDetailHit{At: time.Now(), Det: &core.AlbumDetail{Name: "new"}})
	if len(AlbumDetailCache) != albumDetailCacheMax {
		t.Fatalf("缓存应保持有界 %d，实际 %d", albumDetailCacheMax, len(AlbumDetailCache))
	}
	if _, ok := AlbumDetailCache[first]; !ok {
		t.Fatal("刚访问过的热条目不应被整表清空/淘汰")
	}
	if _, ok := AlbumDetailCache["new-key"]; !ok {
		t.Fatal("新条目应写入缓存")
	}
	if _, ok := AlbumDetailCache["key-B0"]; ok {
		t.Fatal("应只淘汰最久未用的那一条")
	}
	AlbumDetailCacheMu.Unlock()
}

func TestAlbumDetailCachedHitsWithoutFetching(t *testing.T) {
	AlbumDetailCacheMu.Lock()
	old := AlbumDetailCache
	AlbumDetailCache = map[string]AlbumDetailHit{}
	AlbumDetailCacheMu.Unlock()
	t.Cleanup(func() {
		AlbumDetailCacheMu.Lock()
		AlbumDetailCache = old
		AlbumDetailCacheMu.Unlock()
	})

	det := &core.AlbumDetail{Name: "命中"}
	AlbumDetailCache["qq\x00hit"] = AlbumDetailHit{At: time.Now(), Det: det}
	if got := DetailCached(nil, "qq", "hit"); got != det {
		t.Fatalf("成功缓存命中应直接返回原对象: %#v", got)
	}
	AlbumDetailCache["qq\x00bad"] = AlbumDetailHit{At: time.Now(), Det: nil}
	if got := DetailCached(nil, "qq", "bad"); got != nil {
		t.Fatalf("失败缓存命中应返回 nil: %#v", got)
	}
}

func TestAlbumDetailCanceledContextDoesNotCache(t *testing.T) {
	AlbumDetailCacheMu.Lock()
	old := AlbumDetailCache
	AlbumDetailCache = map[string]AlbumDetailHit{}
	AlbumDetailCacheMu.Unlock()
	DetailMu.Lock()
	oldDetail := DetailCache
	DetailCache = map[string]*DetailEntry{}
	DetailMu.Unlock()
	t.Cleanup(func() {
		AlbumDetailCacheMu.Lock()
		AlbumDetailCache = old
		AlbumDetailCacheMu.Unlock()
		DetailMu.Lock()
		DetailCache = oldDetail
		DetailMu.Unlock()
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cfg := provider.NewRuntime(nil).WithContext(ctx)
	if got := DetailCached(cfg, "netease", "42"); got != nil {
		t.Fatalf("取消的上下文不应返回详情: %#v", got)
	}
	if got := AlbumDetailNetease(cfg, "42"); got != nil {
		t.Fatalf("取消的上下文不应返回主源详情: %#v", got)
	}
	if got := AlbumDetailNetease(nil, ""); got != nil {
		t.Fatalf("空专辑 id 应返回 nil: %#v", got)
	}
	AlbumDetailCacheMu.Lock()
	cached := len(AlbumDetailCache)
	AlbumDetailCacheMu.Unlock()
	if cached != 0 {
		t.Fatalf("取消请求不应写入失败缓存")
	}

	det := &core.AlbumDetail{Name: "主源命中"}
	DetailMu.Lock()
	DetailCache["ok"] = &DetailEntry{Detail: det, At: time.Now()}
	DetailMu.Unlock()
	if got := AlbumDetailNetease(nil, "ok"); got != det {
		t.Fatalf("主源缓存命中应返回原对象: %#v", got)
	}
}
