package albumdetail

import (
	"context"
	"runtime"
	"strings"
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
	t.Cleanup(func() {
		AlbumDetailCacheMu.Lock()
		AlbumDetailCache = old
		AlbumDetailCacheMu.Unlock()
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

	// 主源与 DetailCached 共用同一套 source+albumID 缓存键：写入命中后，
	// 两条入口都应直接返回缓存对象，不再回源。
	det := &core.AlbumDetail{Name: "主源命中"}
	AlbumDetailCacheMu.Lock()
	AlbumDetailCache[primaryAlbumSourceName()+"\x00ok"] = AlbumDetailHit{At: time.Now(), Det: det}
	AlbumDetailCacheMu.Unlock()
	if got := AlbumDetailNetease(nil, "ok"); got != det {
		t.Fatalf("主源缓存命中应返回原对象: %#v", got)
	}
	if got := DetailCached(nil, "未知平台", "ok"); got != det {
		t.Fatalf("未识别 source 应回落到主源共享缓存: %#v", got)
	}
}

func TestAlbumDetailCacheIsUnifiedAndBoundedForAllEntries(t *testing.T) {
	AlbumDetailCacheMu.Lock()
	oldCache, oldSeq, oldClock, oldFlys := AlbumDetailCache, albumDetailSeq, albumDetailClock, albumDetailFlys
	AlbumDetailCache = map[string]AlbumDetailHit{}
	albumDetailSeq = map[string]uint64{}
	albumDetailClock = 0
	albumDetailFlys = map[string]*albumDetailFlight{}
	first := detailTestKey(0)
	for i := 0; i < albumDetailCacheMax; i++ {
		albumDetailPutLocked(detailTestKey(i), AlbumDetailHit{At: time.Now(), Det: &core.AlbumDetail{}})
	}
	albumDetailTouchLocked(first)
	// 访问最老键后再插入新的主源专辑：总量仍不超过统一上限，淘汰的是最久未用项。
	albumDetailPutLocked(detailTestKey(albumDetailCacheMax), AlbumDetailHit{At: time.Now(), Det: &core.AlbumDetail{}})
	if len(AlbumDetailCache) != albumDetailCacheMax {
		t.Fatalf("统一缓存应保持有界 %d，实际 %d", albumDetailCacheMax, len(AlbumDetailCache))
	}
	if _, ok := AlbumDetailCache[first]; !ok {
		t.Fatal("刚访问过的主源热条目不应被淘汰")
	}
	if _, ok := AlbumDetailCache[detailTestKey(1)]; ok {
		t.Fatal("应只淘汰最久未用的条目")
	}
	AlbumDetailCacheMu.Unlock()
	t.Cleanup(func() {
		AlbumDetailCacheMu.Lock()
		AlbumDetailCache, albumDetailSeq, albumDetailClock, albumDetailFlys = oldCache, oldSeq, oldClock, oldFlys
		AlbumDetailCacheMu.Unlock()
	})
}

func detailTestKey(i int) string {
	return primaryAlbumSourceName() + "\x00album-" + string(rune('A'+i%26)) + string(rune('0'+i/26))
}

func TestAlbumDetailFetchPanicReleasesWaitersAndFlight(t *testing.T) {
	AlbumDetailCacheMu.Lock()
	oldCache, oldSeq, oldClock, oldFlys := AlbumDetailCache, albumDetailSeq, albumDetailClock, albumDetailFlys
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

	const key = "boom\x00album"
	entered := make(chan struct{})
	release := make(chan struct{})
	leaderDone := make(chan any, 1)
	go func() {
		defer func() { leaderDone <- recover() }()
		detailCachedWithFetcher(nil, "boom", "album", func(*provider.Runtime, string) *core.AlbumDetail {
			close(entered)
			<-release
			panic("fetch exploded")
		})
	}()
	<-entered
	waiterDone := make(chan *core.AlbumDetail, 1)
	go runAlbumDetailWaiter(waiterDone, t, "boom", "album")
	// 轮询等待者栈，确认它已阻塞在同一个 flight 的 chan receive 上再让 leader panic；
	// 不用固定 sleep，避免 CI 繁忙时调度延迟导致等待者错过 flight 后误回源。
	waitForAlbumDetailWaiter(t)
	close(release)
	select {
	case r := <-leaderDone:
		if r == nil {
			t.Fatal("fetch panic 应继续向上传播")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("leader 未返回")
	}
	select {
	case got := <-waiterDone:
		if got != nil {
			t.Fatalf("leader panic 后等待者应得到 nil：%#v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("同键等待者在 leader panic 后永久阻塞")
	}
	AlbumDetailCacheMu.Lock()
	_, inFlight := albumDetailFlys[key]
	_, cached := AlbumDetailCache[key]
	AlbumDetailCacheMu.Unlock()
	if inFlight {
		t.Fatal("panic 后 flight 未清理")
	}
	if cached {
		t.Fatal("panic 不应写入缓存")
	}

	// panic 不毒化同键后续请求。
	det := &core.AlbumDetail{Name: "恢复正常", Songs: []string{"歌"}}
	got := detailCachedWithFetcher(nil, "boom", "album", func(*provider.Runtime, string) *core.AlbumDetail { return det })
	if got != det {
		t.Fatalf("panic 后同键再次请求应正常返回：%#v", got)
	}
}

// 收尾段（已持有 AlbumDetailCacheMu）自身 panic 时不能再次 Lock 造成自锁：
// 必须清理 flight、唤醒等待者、释放缓存锁后让异常继续向上抛。
func TestAlbumDetailTailPanicReleasesLockAndWaiters(t *testing.T) {
	AlbumDetailCacheMu.Lock()
	oldCache, oldSeq, oldClock, oldFlys := AlbumDetailCache, albumDetailSeq, albumDetailClock, albumDetailFlys
	// nil map 写入会触发收尾段 albumDetailPutLocked 内的 panic，用来复现该故障窗口。
	AlbumDetailCache = nil
	albumDetailSeq = map[string]uint64{}
	albumDetailClock = 0
	albumDetailFlys = map[string]*albumDetailFlight{}
	AlbumDetailCacheMu.Unlock()
	t.Cleanup(func() {
		AlbumDetailCacheMu.Lock()
		AlbumDetailCache, albumDetailSeq, albumDetailClock, albumDetailFlys = oldCache, oldSeq, oldClock, oldFlys
		AlbumDetailCacheMu.Unlock()
	})

	const source, albumID = "tailboom", "album"
	const key = source + "\x00" + albumID
	entered := make(chan struct{})
	release := make(chan struct{})
	leaderDone := make(chan any, 1)
	go func() {
		defer func() { leaderDone <- recover() }()
		detailCachedWithFetcher(nil, source, albumID, func(*provider.Runtime, string) *core.AlbumDetail {
			close(entered)
			<-release
			return &core.AlbumDetail{Name: "收尾段 panic", Songs: []string{"歌"}}
		})
	}()
	<-entered
	waiterDone := make(chan *core.AlbumDetail, 1)
	go runAlbumDetailWaiter(waiterDone, t, source, albumID)
	waitForAlbumDetailWaiter(t)
	close(release)
	select {
	case r := <-leaderDone:
		if r == nil {
			t.Fatal("收尾段 panic 应继续向上传播")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("收尾段 panic 后 leader 未返回（可能自锁）")
	}
	select {
	case got := <-waiterDone:
		if got != nil {
			t.Fatalf("收尾段 panic 后等待者应得到 nil：%#v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("收尾段 panic 后等待者未唤醒")
	}
	if !AlbumDetailCacheMu.TryLock() {
		t.Fatal("收尾段 panic 后缓存锁未释放")
	}
	_, inFlight := albumDetailFlys[key]
	AlbumDetailCacheMu.Unlock()
	if inFlight {
		t.Fatal("收尾段 panic 后 flight 未清理")
	}
}

// runAlbumDetailWaiter 用独立命名函数包一层，便于从 goroutine 栈里唯一识别
// 等待者（leader 此时阻塞在测试闭包的 release 通道上，不能用通用函数名区分）。
func runAlbumDetailWaiter(done chan<- *core.AlbumDetail, t *testing.T, source, albumID string) {
	done <- detailCachedWithFetcher(nil, source, albumID, func(*provider.Runtime, string) *core.AlbumDetail {
		t.Error("等待者不应重新回源")
		return nil
	})
}

func waitForAlbumDetailWaiter(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		for _, block := range strings.Split(string(buf[:n]), "\n\n") {
			if strings.Contains(block, "albumdetail.runAlbumDetailWaiter(") && strings.Contains(block, "chan receive") {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待者未进入 singleflight 等待分支：\n%s", buf[:n])
		}
		runtime.Gosched()
	}
}
