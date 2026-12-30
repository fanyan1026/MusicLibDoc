package coverlib

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 缩略图命名 <hash>_w500.jpg 与 GC 使用同一套后缀规则；
// 反解不出哈希会让 CoverStoreRefs 漏算引用，GC 可能误删缩略图。
func TestCoverHashOfPathThumb(t *testing.T) {
	const h = "0123456789abcdef"
	cases := []string{
		"/data/covers/obj/" + h + ".jpg",
		"/data/covers/obj/" + h + "_w500.jpg",
		"data/covers/obj/" + h + "_w500.jpg",
	}
	for _, p := range cases {
		if got := CoverHashOfPath(p); got != h {
			t.Fatalf("CoverHashOfPath(%q) = %q，期望 %q", p, got, h)
		}
	}
	if got := CoverHashOfPath("/data/covers/embedded-deadbeef.jpg"); got != "" {
		t.Fatalf("旧版命名应返回空串，实际 %q", got)
	}
}

const testCoverIndexHash = "0123456789abcdef"

func coverIndexTestDB() map[string]any {
	return map[string]any{"tracks": map[string]any{
		"track": map[string]any{
			"id": "track", "album_id": "album", "album_dir": "/music/album",
			"cover_hash": testCoverIndexHash,
		},
	}}
}

func resetAlbumHashIndexForTest() {
	albumHashMu.Lock()
	albumHashIdx = nil
	albumHashVer = 0
	albumHashMu.Unlock()
}

func resetAlbumLocIndexForTest() {
	albumLocMu.Lock()
	albumLocIdx = nil
	albumLocVer = 0
	albumLocMu.Unlock()
}

// runCoverIndexSingleflightTest 让首个构建停在 DbRead 内，其余请求同时到达；
// 正确的 singleflight 应让等待者复用首个结果，而不是各自再扫一次全表。
func runCoverIndexSingleflightTest(t *testing.T, reset func(), lookup func() bool) {
	t.Helper()
	reset()
	oldRead := coverIndexDBRead
	t.Cleanup(func() {
		coverIndexDBRead = oldRead
		reset()
	})
	var reads atomic.Int32
	entered := make(chan struct{})
	release := make(chan struct{})
	coverIndexDBRead = func(fn func(*model.Library)) {
		if reads.Add(1) == 1 {
			close(entered)
			<-release
		}
		fn(codec.LibraryFromObj(coverIndexTestDB()))
	}

	const workers = 12
	start := make(chan struct{})
	results := make(chan bool, workers)
	var ready sync.WaitGroup
	ready.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			ready.Done()
			<-start
			results <- lookup()
		}()
	}
	ready.Wait()
	close(start)
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("首个索引构建没有进入 DbRead")
	}
	// 给其余 goroutine 一个明确窗口进入缓存等待；即使调度较慢，最终结果
	// 仍必须全部正确，且重建次数不能超过一次。
	time.Sleep(20 * time.Millisecond)
	close(release)
	for i := 0; i < workers; i++ {
		if !<-results {
			t.Fatal("并发索引查询返回了错误结果")
		}
	}
	if got := reads.Load(); got != 1 {
		t.Fatalf("同一版本的并发缓存失效应只重建一次，实际 %d 次", got)
	}
}

func TestAlbumCoverHashConcurrentRebuildSingleflight(t *testing.T) {
	runCoverIndexSingleflightTest(t, resetAlbumHashIndexForTest, func() bool {
		return AlbumCoverHash("album") == testCoverIndexHash
	})
}

func TestAlbumCoverLocatorConcurrentRebuildSingleflight(t *testing.T) {
	runCoverIndexSingleflightTest(t, resetAlbumLocIndexForTest, func() bool {
		dir, single, ok := AlbumCoverLocator("album")
		return dir == "/music/album" && single && ok
	})
}

// 构建期间 DataVersion 改变时，旧快照可返回给当前请求，但不能发布为最新缓存；
// 紧接着的下一次查询必须重建，而不是长期沿用旧版本。
func runCoverIndexVersionChangeTest(t *testing.T, reset func(), lookup func() bool) {
	t.Helper()
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	reset()
	oldRead := coverIndexDBRead
	t.Cleanup(func() {
		coverIndexDBRead = oldRead
		reset()
	})
	reads := 0
	coverIndexDBRead = func(fn func(*model.Library)) {
		reads++
		fn(codec.LibraryFromObj(coverIndexTestDB()))
		if reads == 1 {
			if err := store.DbChange(func(_ *model.Library, ch *store.Change) {
				ch.SetTrack(t.Name(), codec.TrackFromObj(map[string]any{"id": t.Name()}))
			}); err != nil {
				t.Fatalf("模拟构建期间写库失败：%v", err)
			}
		}
	}
	if !lookup() {
		t.Fatal("版本变化当次仍应返回已读取的快照")
	}
	if !lookup() {
		t.Fatal("版本变化后的第二次查询结果不正确")
	}
	if reads != 2 {
		t.Fatalf("构建期间版本变化不应发布旧缓存，两次查询应各重建一次，实际 %d 次", reads)
	}
}

func TestAlbumCoverHashDoesNotPublishChangedVersion(t *testing.T) {
	runCoverIndexVersionChangeTest(t, resetAlbumHashIndexForTest, func() bool {
		return AlbumCoverHash("album") == testCoverIndexHash
	})
}

func TestAlbumCoverLocatorDoesNotPublishChangedVersion(t *testing.T) {
	runCoverIndexVersionChangeTest(t, resetAlbumLocIndexForTest, func() bool {
		dir, single, ok := AlbumCoverLocator("album")
		return dir == "/music/album" && single && ok
	})
}

// 回归：同一专辑里两首曲目字段不一致（合辑、只手工换过一首、部分歌没图）时，
// 封面索引以前取「map 里先遇到的那首」，每次重建都可能换图。现在固定取
// 曲目键最小的那首，和 buildLibrary 的 ts[0] 口径一致。
func TestAlbumCoverIndexDeterministicRepresentative(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetAlbumHashIndexForTest()
	resetAlbumLocIndexForTest()
	t.Cleanup(func() {
		resetAlbumHashIndexForTest()
		resetAlbumLocIndexForTest()
	})

	const wantHash = "aaaaaaaaaaaaaaaa"
	const otherHash = "bbbbbbbbbbbbbbbb"
	if err := store.DbChange(func(_ *model.Library, ch *store.Change) {
		ch.SetTrack("a-first", codec.TrackFromObj(map[string]any{
			"id": "a-first", "album_id": "album", "album_dir": "/music/album",
			"cover_hash": wantHash, "is_single": false,
		}))
		ch.SetTrack("z-last", codec.TrackFromObj(map[string]any{
			"id": "z-last", "album_id": "album", "album_dir": "/music/other",
			"cover_hash": otherHash, "is_single": true,
		}))
	}); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 40; i++ {
		// 每轮强制重建，等价于 DataVersion 变化后浏览器重新拉封面。
		resetAlbumHashIndexForTest()
		if got := AlbumCoverHash("album"); got != wantHash {
			t.Fatalf("第 %d 轮封面哈希应固定取键最小的曲目 %q，实际 %q", i, wantHash, got)
		}
		resetAlbumLocIndexForTest()
		dir, single, ok := AlbumCoverLocator("album")
		if !ok || dir != "/music/album" || single {
			t.Fatalf("第 %d 轮目录/single 应固定取键最小的曲目：dir=%q single=%v ok=%v", i, dir, single, ok)
		}
	}

	// 按专辑取内嵌封面的兜底路径也必须固定：只换过一首封面时不能来回变。
	if got := CoverEmbeddedForAlbumID("album"); got != "" {
		t.Fatalf("没有内嵌封面字段时应返回空，实际 %q", got)
	}
	dir2 := t.TempDir()
	wantPath := filepath.Join(dir2, wantHash+".jpg")
	otherPath := filepath.Join(dir2, otherHash+".jpg")
	for _, p := range []string{wantPath, otherPath} {
		if err := os.WriteFile(p, []byte("cover"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.UpdateTracksChange(func(_ map[string]model.Track, ch *store.Change) {
		ch.SetTrack("a-first", codec.TrackFromObj(map[string]any{
			"id": "a-first", "album_id": "album", "album_dir": "/music/album",
			"cover_hash": wantHash, "cover_embedded_path": wantPath,
		}))
		ch.SetTrack("z-last", codec.TrackFromObj(map[string]any{
			"id": "z-last", "album_id": "album", "album_dir": "/music/other",
			"cover_hash": otherHash, "cover_embedded_path": otherPath,
		}))
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		if got := CoverEmbeddedForAlbumID("album"); got != wantPath {
			t.Fatalf("第 %d 轮专辑内嵌封面应固定取键最小的曲目，实际 %q", i, got)
		}
	}
}
