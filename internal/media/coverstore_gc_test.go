package media

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

const testCoverHash = "0f1e2d3c4b5a6978"

// 手动 force 也必须保留很短的「刚写入」保护：封面编辑是先写缓存、后保存曲库，
// 两者之间没有引用，删掉就会让曲库指向 404。
func TestCoverStoreGCForceKeepsFreshFiles(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	// 各测试用不同哈希：coverAccess 是进程级全局，相同哈希的访问记录会互相污染。
	const hash = "1122334455667788"
	if err := os.MkdirAll(CoverStoreDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{CoverStorePath(hash), CoverStoreThumbPath(hash)} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if _, removed, _, _ := CoverStoreGC(map[string]bool{}, map[string]bool{}, 0); removed != 0 {
		t.Fatalf("刚写入的文件不应被 force GC 删除，实际 removed=%d", removed)
	}

	// 超过保护窗口后才允许清理。
	old := time.Now().Add(-time.Hour)
	for _, p := range []string{CoverStorePath(hash), CoverStoreThumbPath(hash)} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if _, removed, _, _ := CoverStoreGC(map[string]bool{}, map[string]bool{}, 0); removed != 1 {
		t.Fatalf("旧文件应被 force GC 清理，实际 removed=%d", removed)
	}
}

// 缓存文件不存在/为空时必须返回 false，让调用方回退到音频内嵌封面或专辑封面，
// 而不是直接 404。
func TestServeCoverHashMissingOrEmptyReturnsFalse(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetCoverAccessForTest()
	defer resetCoverAccessForTest()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/cover", nil)
	if ServeCoverHash(rec, req, testCoverHash) {
		t.Fatal("缓存文件不存在时应返回 false")
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("返回 false 时不应写响应体，实际 %q", rec.Body.String())
	}

	if err := os.MkdirAll(CoverStoreDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(CoverStorePath(testCoverHash), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	if ServeCoverHash(rec, req, testCoverHash) {
		t.Fatal("0 字节缓存不应被当成有效封面")
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("返回 false 时不应写响应体，实际 %q", rec.Body.String())
	}

	// 非空源图（即使缩略生成失败）仍应发出原图。
	if err := os.WriteFile(CoverStorePath(testCoverHash), []byte("not-a-real-jpeg"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	if !ServeCoverHash(rec, req, testCoverHash) {
		t.Fatal("源图存在且非空时应能发出原图")
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private, max-age=31536000, immutable" {
		t.Fatalf("哈希封面缓存头应为私有长缓存，实际 %q", cc)
	}
}

// 全新安装还没有 obj/ 目录时，手动清理应视为「没有可清理的文件」，
// 不能计入删除失败。
func TestCoverStoreGCMissingObjDirIsNotFailure(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	if _, removed, failed, _ := CoverStoreGC(map[string]bool{}, map[string]bool{}, 0); removed != 0 || failed != 0 {
		t.Fatalf("obj/ 不存在不应报删除失败：removed=%d failed=%d", removed, failed)
	}
}

// 编辑封面时 Pick 可能直接命中几天前的旧缓存（不写盘），随后才保存曲库。
// 这段窗口里必须靠 pin 保护，否则手动 force GC 会把旧缓存当无引用删掉。
func TestPinCoverPathProtectsFromForceGC(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	const hash = "8877665544332211"
	if err := os.MkdirAll(CoverStoreDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{CoverStorePath(hash), CoverStoreThumbPath(hash)} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-24 * time.Hour)
	for _, p := range []string{CoverStorePath(hash), CoverStoreThumbPath(hash)} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}

	unpin := PinCoverPath(CoverStorePath(hash))
	if unpin == nil {
		t.Fatal("文件存在时应成功 pin")
	}
	if PinCoverPath(CoverStorePath("fedcba9876543210")) != nil {
		t.Fatal("文件不存在时 PinCoverPath 应返回 nil")
	}
	if _, removed, _, _ := CoverStoreGC(map[string]bool{}, map[string]bool{}, 0); removed != 0 {
		t.Fatalf("pinned 封面不应被 force GC 删除，实际 removed=%d", removed)
	}
	unpin()
	unpin() // 幂等，重复调用不应把别人 pin 的计数减掉
	if _, removed, _, _ := CoverStoreGC(map[string]bool{}, map[string]bool{}, 0); removed != 1 {
		t.Fatalf("unpin 后旧缓存应可被清理，实际 removed=%d", removed)
	}
}

// 根目录旧图（32/64 位 hex 专辑缩略图、embedded-*.jpg）反解不出 16 位哈希，
// 按契约不支持 pin：PinCoverPath 返回 nil，GC 靠「删除标记 + 请求等待」保证
// 不并发删除。固定这个契约，避免以后误以为根目录也受 pin 保护。
func TestRootLegacyCoverIsNotPinnable(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	if err := os.MkdirAll(CoverRoot(), 0o750); err != nil {
		t.Fatal(err)
	}
	name := "1122334455667788aabbccddeeff0011.jpg" // 32 位 hex：旧版专辑缩略图
	p := CoverRoot() + string(os.PathSeparator) + name
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if unpin := PinCoverPath(p); unpin != nil {
		unpin()
		t.Fatal("根目录旧图不应支持 pin")
	}
	old := time.Now().Add(-24 * time.Hour)
	if err := os.Chtimes(p, old, old); err != nil {
		t.Fatal(err)
	}
	if _, removed, failed, statFailed := CoverStoreGC(map[string]bool{}, map[string]bool{}, 0); removed != 1 {
		t.Fatalf("未 pin 的根目录旧图应被 force GC 清理，实际 removed=%d failed=%d statFailed=%d",
			removed, failed, statFailed)
	}
}

// 自动 GC 用 abort 给任务让路：任务一开始就不再删除，剩余文件留到下一轮。
func TestCoverStoreGCAbortStopsDeleting(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	const hash = "aabbccdd11223344"
	if err := os.MkdirAll(CoverStoreDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	p := CoverStorePath(hash)
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-24 * time.Hour)
	if err := os.Chtimes(p, old, old); err != nil {
		t.Fatal(err)
	}

	if _, removed, _, _ := CoverStoreGC(map[string]bool{}, map[string]bool{}, 0, func() bool { return true }); removed != 0 {
		t.Fatalf("abort 为真时不应删除，实际 removed=%d", removed)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("abort 后文件应保留：%v", err)
	}
	if _, removed, _, _ := CoverStoreGC(map[string]bool{}, map[string]bool{}, 0, func() bool { return false }); removed != 1 {
		t.Fatalf("abort 为假时应正常清理，实际 removed=%d", removed)
	}
}

// pin 的 stat+计数与 GC 的删除必须互斥：并发交错时，只要 PinCoverPath 返回成功，
// 文件就必须仍然存在（否则调用方会把失效路径写进曲库）。
func TestPinCoverPathConcurrentWithGC(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	const hash = "1234abcd5678ef90"
	if err := os.MkdirAll(CoverStoreDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	p := CoverStorePath(hash)
	old := time.Now().Add(-24 * time.Hour)
	for i := 0; i < 100; i++ {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
		var unpin func()
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			unpin = PinCoverPath(p)
		}()
		go func() {
			defer wg.Done()
			_, _, _, _ = CoverStoreGC(map[string]bool{}, map[string]bool{}, 0)
		}()
		wg.Wait()
		if unpin != nil {
			if _, err := os.Stat(p); err != nil {
				t.Fatalf("第 %d 轮：pin 成功后文件被 GC 删除了：%v", i, err)
			}
			unpin()
		}
	}
	_ = os.Remove(p)
}

// 专辑目录缩略图是像浏览器缓存一样的派生文件：自动模式超过 TTL 没再生成就回收，
// 新生成的保留，避免 data/covers 根目录无限增长。
func TestCoverStoreGCAutoRemovesOldAlbumThumb(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	if err := os.MkdirAll(CoverRoot(), 0o750); err != nil {
		t.Fatal(err)
	}
	oldThumb := filepath.Join(CoverRoot(), strings.Repeat("a", 64)+".jpg")
	freshThumb := filepath.Join(CoverRoot(), strings.Repeat("b", 64)+".jpg")
	for _, p := range []string{oldThumb, freshThumb} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	old := time.Now().Add(-31 * 24 * time.Hour)
	if err := os.Chtimes(oldThumb, old, old); err != nil {
		t.Fatal(err)
	}

	if _, removed, _, _ := CoverStoreGC(map[string]bool{}, map[string]bool{}, 1<<30); removed != 1 {
		t.Fatalf("只应回收过期缩略图，实际 removed=%d", removed)
	}
	if _, err := os.Stat(oldThumb); !os.IsNotExist(err) {
		t.Fatalf("过期缩略图应被删除：%v", err)
	}
	if _, err := os.Stat(freshThumb); err != nil {
		t.Fatalf("新缩略图应保留：%v", err)
	}
	_ = os.Remove(freshThumb)
}

// ServeCover 的 stat + ServeFile 与 GC 删除缩略图并发时，不能出现「声称有缩略图
// 却发出 404」：要么发缩略图，要么回落到原图，响应必须始终有内容。
func TestServeCoverConcurrentWithGC(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	srcDir := filepath.Join(t.TempDir(), "album")
	if err := os.MkdirAll(srcDir, 0o750); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(srcDir, "cover.jpg")
	if err := os.WriteFile(src, []byte("src-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	thumb := CoverThumbPath(src)
	if err := os.MkdirAll(filepath.Dir(thumb), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(thumb, []byte("thumb-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-24 * time.Hour)
	if err := os.Chtimes(thumb, old, old); err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 20; i++ {
			_, _, _, _ = CoverStoreGC(map[string]bool{}, map[string]bool{}, 0)
		}
	}()
	for i := 0; i < 50; i++ {
		rec := httptest.NewRecorder()
		ServeCover(rec, httptest.NewRequest("GET", "/api/cover", nil), src)
		if rec.Code != 200 || rec.Body.Len() == 0 {
			t.Fatalf("第 %d 次请求应返回 200 且有内容，实际 code=%d len=%d", i, rec.Code, rec.Body.Len())
		}
	}
	<-done
}

// 自动 GC 不能删掉最近还在被访问的专辑缩略图（即使生成时间已超过 TTL）。
func TestAutoGCKeepsRecentlyServedThumb(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	srcDir := filepath.Join(t.TempDir(), "album")
	if err := os.MkdirAll(srcDir, 0o750); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(srcDir, "cover.jpg")
	if err := os.WriteFile(src, []byte("src-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	thumb := CoverThumbPath(src)
	if err := os.MkdirAll(filepath.Dir(thumb), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(thumb, []byte("thumb-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-31 * 24 * time.Hour)
	if err := os.Chtimes(thumb, old, old); err != nil {
		t.Fatal(err)
	}
	// 模拟用户刚看过这张封面：命中时间只记在内存里。
	ServeCover(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/cover", nil), src)

	if _, removed, _, _ := CoverStoreGC(map[string]bool{}, map[string]bool{}, 1<<30); removed != 0 {
		t.Fatalf("最近被访问的缩略图不应被自动清理，实际 removed=%d", removed)
	}
	if _, err := os.Stat(thumb); err != nil {
		t.Fatalf("热缩略图应保留：%v", err)
	}
	// 手动 force 语义不变：仍会清掉派生缩略图。
	if _, removed, _, _ := CoverStoreGC(map[string]bool{}, map[string]bool{}, 0); removed != 1 {
		t.Fatalf("手动 force 应清掉专辑缩略图，实际 removed=%d", removed)
	}
}

// covers/ 本身读不了（这里用普通文件模拟 ENOTDIR）时，统计要返回错误，
// 而不是把「读不了」显示成空缓存。
func TestCoverStoreStatsReportsReadError(t *testing.T) {
	// Windows 会把「路径中间是文件」统一映射成 not-exist，无法构造「读到一半失败」；
	// 该用例在 Linux（ENOTDIR）上执行。
	if runtime.GOOS == "windows" {
		t.Skip("Windows 无法用文件占位目录来构造非 not-exist 的读取错误")
	}
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	_ = os.RemoveAll(CoverRoot())
	if err := os.MkdirAll(filepath.Dir(CoverRoot()), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(CoverRoot(), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, _, err := CoverStoreStats(); err == nil {
		t.Fatal("covers/ 不可读时应返回错误")
	}
}

// resetCoverAccessForTest 避免访问表/退避状态在测试之间互相污染。
func resetCoverAccessForTest() {
	coverAccessMu.Lock()
	coverAccess = map[string]int64{}
	coverAccessLoaded = false
	coverAccessNextLoadAt = 0
	coverAccessDirty = false
	coverAccessMu.Unlock()
}

// obj/ 内容寻址封面的访问时间同样要参与自动 GC 判断：刚看过的热图不能被回收。
func TestAutoGCKeepsRecentlyTouchedObjCover(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetCoverAccessForTest()
	defer resetCoverAccessForTest()
	if err := os.MkdirAll(CoverStoreDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	const hot = "aaaabbbbccccdddd"
	const cold = "1111222233334444"
	old := time.Now().Add(-24 * time.Hour)
	for _, h := range []string{hot, cold} {
		for _, p := range []string{CoverStorePath(h), CoverStoreThumbPath(h)} {
			if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(p, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	touchCover(hot)

	// limit=1 字节：必然超限，只应删掉没有访问记录的 cold。
	if _, removed, _, _ := CoverStoreGC(map[string]bool{}, map[string]bool{}, 1); removed != 1 {
		t.Fatalf("只应回收冷门封面，实际 removed=%d", removed)
	}
	if _, err := os.Stat(CoverStorePath(hot)); err != nil {
		t.Fatalf("刚访问过的内容寻址封面应保留：%v", err)
	}
	if _, err := os.Stat(CoverStorePath(cold)); !os.IsNotExist(err) {
		t.Fatalf("冷门封面应被回收：%v", err)
	}

	// 手动 force 只看文件新鲜度，不能让刚访问过的旧 obj 封面逃过清理。
	if _, removed, _, _ := CoverStoreGC(map[string]bool{}, map[string]bool{}, 0); removed != 1 {
		t.Fatalf("手动 force 应忽略访问时间并清理旧 obj 封面，实际 removed=%d", removed)
	}
}

// access.json 暂时读不了时不能标记「已加载」，否则 GC 会用空表覆盖原记录。
func TestAccessFileReadFailureDoesNotMarkLoaded(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetCoverAccessForTest()
	defer resetCoverAccessForTest()

	if err := os.MkdirAll(filepath.Dir(coverAccessFile()), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(coverAccessFile(), 0o750); err != nil {
		t.Fatal(err)
	}
	if _, ok := coverAccessAt("aaaabbbbccccdddd"); ok {
		t.Fatal("空表不应有命中")
	}
	coverAccessMu.Lock()
	loaded := coverAccessLoaded
	coverAccessMu.Unlock()
	if loaded {
		t.Fatal("读取失败不应把访问表标记为已加载")
	}

	// 恢复成正常文件后应能重新加载。
	if err := os.Remove(coverAccessFile()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(coverAccessFile(), []byte(`{"aaaabbbbccccdddd":123}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// 退避期还没过：模拟 30 秒已过去，验证能重新加载。
	coverAccessMu.Lock()
	coverAccessNextLoadAt = 0
	coverAccessMu.Unlock()
	if at, ok := coverAccessAt("aaaabbbbccccdddd"); !ok || at != 123 {
		t.Fatalf("恢复后应重新加载访问表，got at=%d ok=%v", at, ok)
	}
}

// ensure 合并磁盘记录时，不能把内存里更新的命中覆盖成旧值。
func TestAccessLoadKeepsNewerMemoryHit(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetCoverAccessForTest()
	defer resetCoverAccessForTest()
	coverAccessMu.Lock()
	coverAccess = map[string]int64{"aaaabbbbccccdddd": 200, "1111222233334444": 200}
	coverAccessMu.Unlock()

	if err := os.MkdirAll(filepath.Dir(coverAccessFile()), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(coverAccessFile(), []byte(`{"aaaabbbbccccdddd":100,"1111222233334444":300}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if at, _ := coverAccessAt("aaaabbbbccccdddd"); at != 200 {
		t.Fatalf("磁盘旧值不应覆盖内存新命中，got %d", at)
	}
	if at, _ := coverAccessAt("1111222233334444"); at != 300 {
		t.Fatalf("磁盘更新的值应被采用，got %d", at)
	}
}

// 访问表读不了时，prune 不能写盘（否则旧访问时间会被 0 覆盖）。
func TestPruneSkipsWriteWhenAccessUnreadable(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetCoverAccessForTest()
	defer resetCoverAccessForTest()
	coverAccessMu.Lock()
	coverAccess = map[string]int64{"aaaabbbbccccdddd": 200}
	coverAccessMu.Unlock()

	if err := os.MkdirAll(filepath.Dir(coverAccessFile()), 0o750); err != nil {
		t.Fatal(err)
	}
	// 用目录占位，让 ReadFile 失败且不是 not-exist。
	if err := os.Mkdir(coverAccessFile(), 0o750); err != nil {
		t.Fatal(err)
	}
	pruneCoverAccess(map[string]int64{})
	if st, err := os.Stat(coverAccessFile()); err != nil || !st.IsDir() {
		t.Fatalf("prune 不应在访问表不可读时写盘：err=%v", err)
	}
}

// 多个候选 + access.json 读失败时，整次 GC 只能读一次磁盘，不能每个候选重读。
func TestGCReadsAccessFileOnceOnFailure(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetCoverAccessForTest()
	oldRead := readCoverAccessFile
	reads := 0
	readCoverAccessFile = func(string) ([]byte, error) {
		reads++
		return nil, os.ErrPermission
	}
	defer func() {
		readCoverAccessFile = oldRead
		resetCoverAccessForTest()
	}()

	if err := os.MkdirAll(CoverStoreDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-24 * time.Hour)
	for _, h := range []string{"aaaabbbbccccdddd", "1111222233334444", "5555666677778888"} {
		p := CoverStorePath(h)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	_, _, _, _ = CoverStoreGC(map[string]bool{}, map[string]bool{}, 0)
	if reads != 1 {
		t.Fatalf("access.json 读失败时整次 GC 应只读一次，实际 %d 次", reads)
	}
	// 退避期内再次 GC 不应再读盘。
	_, _, _, _ = CoverStoreGC(map[string]bool{}, map[string]bool{}, 0)
	if reads != 1 {
		t.Fatalf("退避期内不应重复读 access.json，实际 %d 次", reads)
	}
}

// 被删除的缩略图不应在命中表里再残留一轮。
func TestThumbHitEntryRemovedAfterDelete(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	if err := os.MkdirAll(CoverRoot(), 0o750); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(CoverRoot(), strings.Repeat("c", 64)+".jpg")
	if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-24 * time.Hour)
	if err := os.Chtimes(p, old, old); err != nil {
		t.Fatal(err)
	}
	touchCoverThumb(p)
	if _, removed, _, _ := CoverStoreGC(map[string]bool{}, map[string]bool{}, 0); removed != 1 {
		t.Fatalf("force 应删除旧缩略图，实际 removed=%d", removed)
	}
	if _, ok := coverThumbHitAt(p); ok {
		t.Fatal("已删除缩略图的命中记录应立即清掉")
	}
}

// 原图很旧、缩略图刚生成（还没 touch）时，force GC 不能把这个新缩略图当旧文件删掉。
func TestForceGCKeepsFreshObjThumb(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetCoverAccessForTest()
	defer resetCoverAccessForTest()
	if err := os.MkdirAll(CoverStoreDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	const hash = "aaaabbbbccccdddd"
	old := time.Now().Add(-48 * time.Hour)
	if err := os.WriteFile(CoverStorePath(hash), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(CoverStorePath(hash), old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(CoverStoreThumbPath(hash), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, removed, _, _ := CoverStoreGC(map[string]bool{}, map[string]bool{}, 0); removed != 0 {
		t.Fatalf("刚生成的缩略图应受新鲜保护，实际 removed=%d", removed)
	}
	if _, err := os.Stat(CoverStoreThumbPath(hash)); err != nil {
		t.Fatalf("缩略图应保留：%v", err)
	}

	// 原图缺失、只剩新鲜缩略图时同样不能删。
	if err := os.Remove(CoverStorePath(hash)); err != nil {
		t.Fatal(err)
	}
	if _, removed, _, _ := CoverStoreGC(map[string]bool{}, map[string]bool{}, 0); removed != 0 {
		t.Fatalf("原图缺失时新鲜缩略图也不应被删，实际 removed=%d", removed)
	}
}

// access.json 读不了时，本进程 touchCover 记下的内存热点仍要参与 GC 判断。
func TestGCUsesMemoryHitsWhenAccessUnreadable(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetCoverAccessForTest()
	defer resetCoverAccessForTest()
	oldRead := readCoverAccessFile
	readCoverAccessFile = func(string) ([]byte, error) { return nil, os.ErrPermission }
	defer func() { readCoverAccessFile = oldRead }()

	if err := os.MkdirAll(CoverStoreDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	const hot = "aaaabbbbccccdddd"
	const cold = "1111222233334444"
	old := time.Now().Add(-24 * time.Hour)
	for _, h := range []string{hot, cold} {
		p := CoverStorePath(h)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	// 只记内存，不依赖 access.json。
	touchCover(hot)

	if _, removed, _, _ := CoverStoreGC(map[string]bool{}, map[string]bool{}, 1); removed != 1 {
		t.Fatalf("应只回收冷门封面，实际 removed=%d", removed)
	}
	if _, err := os.Stat(CoverStorePath(hot)); err != nil {
		t.Fatalf("内存热点应保留：%v", err)
	}
	if _, err := os.Stat(CoverStorePath(cold)); !os.IsNotExist(err) {
		t.Fatalf("冷门封面应被回收：%v", err)
	}
}

// 访问表写盘失败后要保持 dirty，下一轮即使内容没变也要重试写入。
func TestPruneRetriesWriteAfterFailure(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetCoverAccessForTest()
	defer resetCoverAccessForTest()

	// 用普通文件占住 covers/，让写盘失败。
	_ = os.RemoveAll(CoverRoot())
	if err := os.MkdirAll(filepath.Dir(CoverRoot()), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(CoverRoot(), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 标记为已加载，跳过读盘，直接验证写盘失败路径。
	coverAccessMu.Lock()
	coverAccessLoaded = true
	coverAccessNextLoadAt = 0
	coverAccessMu.Unlock()
	keep := map[string]int64{"aaaabbbbccccdddd": 0}
	pruneCoverAccess(keep)
	coverAccessMu.Lock()
	dirty := coverAccessDirty
	coverAccessMu.Unlock()
	if !dirty {
		t.Fatal("写盘失败后应保持 dirty")
	}

	// 恢复目录：即使内容没再变化，也应因 dirty 重试并成功写盘。
	if err := os.Remove(CoverRoot()); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(CoverRoot(), 0o750); err != nil {
		t.Fatal(err)
	}
	coverAccessMu.Lock()
	coverAccessLoaded = true
	coverAccessNextLoadAt = 0
	coverAccessMu.Unlock()
	pruneCoverAccess(keep)
	coverAccessMu.Lock()
	dirty = coverAccessDirty
	coverAccessMu.Unlock()
	if dirty {
		t.Fatal("写盘成功后应清除 dirty")
	}
	if _, err := os.Stat(coverAccessFile()); err != nil {
		t.Fatalf("dirty 重试应写出 access.json：%v", err)
	}
}

// access.json 已加载后，新的内存命中即使没有改变 prune 前后的内存表，也必须落盘。
func TestTouchCoverAfterAccessLoadedPersistsOnPrune(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetCoverAccessForTest()
	defer resetCoverAccessForTest()

	const hash = "2222333344445555"
	if err := os.MkdirAll(filepath.Dir(coverAccessFile()), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(coverAccessFile(), []byte(`{"2222333344445555":100}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if at, ok := coverAccessAt(hash); !ok || at != 100 {
		t.Fatalf("应先加载磁盘旧值，got at=%d ok=%v", at, ok)
	}

	touchCover(hash)
	// snap 与内存表完全一致，changed=false；只有 touch 设置的 dirty 会触发写盘。
	pruneCoverAccess(map[string]int64{hash: 0})

	b, err := os.ReadFile(coverAccessFile())
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]int64
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("prune 后 access.json 应为合法 JSON：%v", err)
	}
	if got[hash] <= 100 {
		t.Fatalf("加载后的新命中应落盘，got %d", got[hash])
	}
}

// 损坏文件按空表恢复后，即使 keep 也为空、没有表内容变化，也要立即重写。
func TestPruneRewritesCorruptAccessFile(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetCoverAccessForTest()
	defer resetCoverAccessForTest()

	if err := os.MkdirAll(filepath.Dir(coverAccessFile()), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(coverAccessFile(), []byte(`{not-json`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := coverAccessAt("aaaabbbbccccdddd"); ok {
		t.Fatal("损坏的访问表应按空表处理")
	}
	pruneCoverAccess(map[string]int64{})

	b, err := os.ReadFile(coverAccessFile())
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]int64
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("损坏文件应被重写为合法 JSON：%v", err)
	}
	if len(got) != 0 {
		t.Fatalf("空内存表应重写为空访问表，got %v", got)
	}
}

// 扫描目录后两个文件都被其它进程删掉时，不能把这次扫描误计成一次成功删除。
func TestCoverStoreGCDoesNotCountAlreadyMissingPair(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetCoverAccessForTest()
	defer resetCoverAccessForTest()

	const hash = "6666777788889999"
	if err := os.MkdirAll(CoverStoreDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-24 * time.Hour)
	for _, p := range []string{CoverStorePath(hash), CoverStoreThumbPath(hash)} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}

	oldRemove := removeCoverFile
	removeCoverFile = func(string) error { return os.ErrNotExist }
	defer func() { removeCoverFile = oldRemove }()

	freed, removed, failed, statFailed := CoverStoreGC(map[string]bool{}, map[string]bool{}, 0)
	if freed != 0 || removed != 0 || failed != 0 || statFailed != 0 {
		t.Fatalf("两个文件均已不存在时不应计数：freed=%d removed=%d failed=%d statFailed=%d",
			freed, removed, failed, statFailed)
	}
}

// stubDirEntry 让测试可以为 Info() 注入错误，模拟 ACL 异常下 stat 失败。
type stubDirEntry struct {
	name    string
	infoErr error
}

func (s stubDirEntry) Name() string      { return s.name }
func (s stubDirEntry) IsDir() bool       { return false }
func (s stubDirEntry) Type() fs.FileMode { return 0 }

func (s stubDirEntry) Info() (fs.FileInfo, error) {
	if s.infoErr != nil {
		return nil, s.infoErr
	}
	return os.Stat(filepath.Join(CoverStoreDir(), s.name))
}

// 零字节封面删除成功也要计一次清理：字节数为 0 不等于「文件不存在」。
func TestGCDoesNotCountZeroBytePair(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetCoverAccessForTest()
	defer resetCoverAccessForTest()

	const hash = "0000111122223333"
	if err := os.MkdirAll(CoverStoreDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	for _, p := range []string{CoverStorePath(hash), CoverStoreThumbPath(hash)} {
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}

	freed, removed, failed, statFailed := CoverStoreGC(map[string]bool{}, map[string]bool{}, 0)
	if removed != 1 || freed != 0 || failed != 0 || statFailed != 0 {
		t.Fatalf("零字节文件删除应计一次清理：freed=%d removed=%d failed=%d statFailed=%d",
			freed, removed, failed, statFailed)
	}
	for _, p := range []string{CoverStorePath(hash), CoverStoreThumbPath(hash)} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("零字节封面应被删除：%v", err)
		}
	}
}

// Info() 失败时大小未知（按 0 记账），但删除成功仍要计一次清理，
// 不能因为字节数为 0 就当成「文件本来就不在」。
func TestGCCountsDeleteWhenInfoFails(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetCoverAccessForTest()
	defer resetCoverAccessForTest()

	const hash = "0123456789abcdee"
	if err := os.MkdirAll(CoverStoreDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	for _, p := range []string{CoverStorePath(hash), CoverStoreThumbPath(hash)} {
		if err := os.WriteFile(p, []byte("xxxx"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}

	oldDir := readCoverDir
	readCoverDir = func(string) ([]fs.DirEntry, error) {
		return []fs.DirEntry{
			stubDirEntry{name: hash + ".jpg", infoErr: os.ErrPermission},
			stubDirEntry{name: hash + coverThumbSuffix + ".jpg", infoErr: os.ErrPermission},
		}, nil
	}
	defer func() { readCoverDir = oldDir }()

	freed, removed, failed, statFailed := CoverStoreGC(map[string]bool{}, map[string]bool{}, 0)
	if removed != 1 {
		t.Fatalf("Info 失败但删除成功仍应计一次清理，实际 removed=%d", removed)
	}
	if freed != 0 {
		t.Fatalf("大小未知时 freed 应为 0，实际 %d", freed)
	}
	// 两个文件都真正删掉了：不能算删除失败，只能算「无法检查」。
	if failed != 0 {
		t.Fatalf("文件已删除成功时不应计删除失败，实际 %d", failed)
	}
	if statFailed != 2 {
		t.Fatalf("两个文件 Info 失败应各计一次无法检查，实际 %d", statFailed)
	}
	for _, p := range []string{CoverStorePath(hash), CoverStoreThumbPath(hash)} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("文件应已被删除：%v", err)
		}
	}
}

// 自动模式判断容量必须按实际占用算：一对文件在枚举后已被别的进程删掉时，
// 不能把它们的旧大小继续留在 total 里，否则会接着多删后面的冷门封面。
func TestAutoGCDoesNotOverDeleteWhenPairAlreadyGone(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetCoverAccessForTest()
	defer resetCoverAccessForTest()

	const gone = "aaaabbbb11112222"
	const cold = "ccccdddd33334444"
	if err := os.MkdirAll(CoverStoreDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	payload := strings.Repeat("x", 100)
	for _, h := range []string{gone, cold} {
		for _, p := range []string{CoverStorePath(h), CoverStoreThumbPath(h)} {
			if err := os.WriteFile(p, []byte(payload), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	// gone 更旧，保证先被处理：只有 total 没按实际占用校正时才会波及 cold。
	oldGone := time.Now().Add(-48 * time.Hour)
	oldCold := time.Now().Add(-24 * time.Hour)
	for _, p := range []string{CoverStorePath(gone), CoverStoreThumbPath(gone)} {
		if err := os.Chtimes(p, oldGone, oldGone); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{CoverStorePath(cold), CoverStoreThumbPath(cold)} {
		if err := os.Chtimes(p, oldCold, oldCold); err != nil {
			t.Fatal(err)
		}
	}

	oldRemove := removeCoverFile
	removeCoverFile = func(p string) error {
		if strings.Contains(p, gone) {
			return os.ErrNotExist
		}
		return oldRemove(p)
	}
	defer func() { removeCoverFile = oldRemove }()

	// 两个哈希共 400 字节，limit=250：清掉已消失的 gone 后应立刻停止。
	freed, removed, failed, statFailed := CoverStoreGC(map[string]bool{}, map[string]bool{}, 250)
	if freed != 0 || removed != 0 || failed != 0 || statFailed != 0 {
		t.Fatalf("已消失的文件不应计数：freed=%d removed=%d failed=%d statFailed=%d",
			freed, removed, failed, statFailed)
	}
	for _, p := range []string{CoverStorePath(cold), CoverStoreThumbPath(cold)} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("容量已回到上限以内，不应继续删除后续封面：%v", err)
		}
	}
}

// 原图已被别的进程删掉、只删掉缩略图时，freed 只能按实际删除的字节计。
func TestGCFreedCountsOnlyDeletedBytes(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetCoverAccessForTest()
	defer resetCoverAccessForTest()

	const hash = "eeeeffff55556666"
	const origSize = 300
	const thumbSize = 40
	if err := os.MkdirAll(CoverStoreDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(CoverStorePath(hash), []byte(strings.Repeat("o", origSize)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(CoverStoreThumbPath(hash), []byte(strings.Repeat("t", thumbSize)), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-24 * time.Hour)
	for _, p := range []string{CoverStorePath(hash), CoverStoreThumbPath(hash)} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}

	oldRemove := removeCoverFile
	removeCoverFile = func(p string) error {
		if p == CoverStorePath(hash) {
			return os.ErrNotExist
		}
		return oldRemove(p)
	}
	defer func() { removeCoverFile = oldRemove }()

	freed, removed, failed, statFailed := CoverStoreGC(map[string]bool{}, map[string]bool{}, 0)
	if freed != thumbSize {
		t.Fatalf("freed 只应统计真正删除的缩略图字节，期望 %d，实际 %d", thumbSize, freed)
	}
	if removed != 1 || failed != 0 || statFailed != 0 {
		t.Fatalf("哈希已完全消失应算一次删除：removed=%d failed=%d statFailed=%d", removed, failed, statFailed)
	}
}

// 只删掉一个文件时，total 要按「删掉的 + 本来就已消失的」一起校正，
// 否则自动模式会以为还超限，继续多删后面的封面。
func TestAutoGCUsesActualUsageAfterPartialDelete(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetCoverAccessForTest()
	defer resetCoverAccessForTest()

	const partial = "abcdabcd12345678"
	const cold = "deadbeef87654321"
	if err := os.MkdirAll(CoverStoreDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, f := range []struct {
		path string
		size int
	}{
		{CoverStorePath(partial), 300},
		{CoverStoreThumbPath(partial), 40},
		{CoverStorePath(cold), 200},
		{CoverStoreThumbPath(cold), 20},
	} {
		if err := os.WriteFile(f.path, []byte(strings.Repeat("x", f.size)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	oldPartial := time.Now().Add(-48 * time.Hour)
	oldCold := time.Now().Add(-24 * time.Hour)
	for _, p := range []string{CoverStorePath(partial), CoverStoreThumbPath(partial)} {
		if err := os.Chtimes(p, oldPartial, oldPartial); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{CoverStorePath(cold), CoverStoreThumbPath(cold)} {
		if err := os.Chtimes(p, oldCold, oldCold); err != nil {
			t.Fatal(err)
		}
	}

	oldRemove := removeCoverFile
	removeCoverFile = func(p string) error {
		if p == CoverStoreThumbPath(partial) {
			return os.ErrNotExist
		}
		return oldRemove(p)
	}
	defer func() { removeCoverFile = oldRemove }()

	// 共 560 字节，limit=250：partial 的缩略图已消失 + 原图 300 字节删掉后
	// 实际占用只剩 220，应立即停止，不能再删 cold。
	freed, removed, failed, statFailed := CoverStoreGC(map[string]bool{}, map[string]bool{}, 250)
	if freed != 300 || removed != 1 || failed != 0 || statFailed != 0 {
		t.Fatalf("应按实际删除记账：freed=%d removed=%d failed=%d statFailed=%d",
			freed, removed, failed, statFailed)
	}
	for _, p := range []string{CoverStorePath(cold), CoverStoreThumbPath(cold)} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("实际占用已回到上限以内，不应继续删除后续封面：%v", err)
		}
	}
}

// 缩略图删掉、原图删除失败时，已释放的缩略图字节仍要记入 freed；
// 哈希没删干净，保留在 keep 集合里等下一轮。
func TestGCKeepsFreedWhenOrigRemoveFails(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetCoverAccessForTest()
	defer resetCoverAccessForTest()

	const hash = "9999888877776666"
	const thumbSize = 40
	if err := os.MkdirAll(CoverStoreDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(CoverStorePath(hash), []byte("orig"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(CoverStoreThumbPath(hash), []byte(strings.Repeat("t", thumbSize)), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-24 * time.Hour)
	for _, p := range []string{CoverStorePath(hash), CoverStoreThumbPath(hash)} {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}

	// 预置一条访问记录，用来确认「没删干净」时哈希仍在 keep 集合里。
	if err := os.MkdirAll(filepath.Dir(coverAccessFile()), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(coverAccessFile(), []byte(`{"9999888877776666":100}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := coverAccessAt(hash); !ok {
		t.Fatal("预置的访问记录应能加载")
	}

	oldRemove := removeCoverFile
	removeCoverFile = func(p string) error {
		if p == CoverStorePath(hash) {
			return os.ErrPermission
		}
		return oldRemove(p)
	}
	defer func() { removeCoverFile = oldRemove }()

	freed, removed, failed, statFailed := CoverStoreGC(map[string]bool{}, map[string]bool{}, 0)
	if freed != thumbSize {
		t.Fatalf("已删除的缩略图应计入 freed，期望 %d，实际 %d", thumbSize, freed)
	}
	if removed != 0 || failed != 1 || statFailed != 0 {
		t.Fatalf("原图删除失败不应算一次删除：removed=%d failed=%d statFailed=%d", removed, failed, statFailed)
	}
	if at := coverAccessAtMemory(hash); at != 100 {
		t.Fatalf("哈希未删干净时应保留访问记录，实际 %d", at)
	}
}

// obj、根目录旧图和 tmp 的实际删除都不能再持有 coverStoreMu 全局写锁。
func TestCoverStoreGCRemoveOutsideGlobalWriteLock(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	resetCoverAccessForTest()
	defer resetCoverAccessForTest()
	const hash = "13572468abcdef00"
	if err := os.MkdirAll(CoverStoreDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	objPath := CoverStorePath(hash)
	rootThumb := filepath.Join(CoverRoot(), strings.Repeat("d", 64)+".jpg")
	tmpPath := filepath.Join(CoverRoot(), "orphan.123.tmp")
	old := time.Now().Add(-24 * time.Hour)
	for _, p := range []string{objPath, rootThumb, tmpPath} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}

	oldRemove := removeCoverFile
	removeCoverFile = func(p string) error {
		if !coverStoreMu.TryRLock() {
			t.Errorf("删除 %s 时仍持有 coverStoreMu 写锁", p)
		} else {
			coverStoreMu.RUnlock()
		}
		return oldRemove(p)
	}
	defer func() { removeCoverFile = oldRemove }()

	_, removed, failed, statFailed := CoverStoreGC(map[string]bool{}, map[string]bool{}, 0)
	if removed != 2 || failed != 0 || statFailed != 0 {
		t.Fatalf("应删除 obj 与根目录缩略图各一个：removed=%d failed=%d statFailed=%d", removed, failed, statFailed)
	}
	for _, p := range []string{objPath, rootThumb, tmpPath} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("旧缓存应已删除：%s err=%v", p, err)
		}
	}
}

// 候选集合是锁外构建的；处理前一个文件时新增的引用必须能保护后一个候选。
func TestCoverStoreGCRechecksRefsBeforeDelete(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	const first = "11110000aaaabbbb"
	const second = "22220000ccccdddd"
	if err := os.MkdirAll(CoverStoreDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{first, second} {
		if err := os.WriteFile(CoverStorePath(h), []byte(h), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for h, age := range map[string]time.Duration{first: 48 * time.Hour, second: 24 * time.Hour} {
		at := time.Now().Add(-age)
		if err := os.Chtimes(CoverStorePath(h), at, at); err != nil {
			t.Fatal(err)
		}
	}
	refs := map[string]bool{}
	oldRemove := removeCoverFile
	removeCoverFile = func(p string) error {
		if p == CoverStorePath(first) {
			refs[second] = true
		}
		return oldRemove(p)
	}
	defer func() { removeCoverFile = oldRemove }()

	if _, removed, _, _ := CoverStoreGC(refs, map[string]bool{}, 0); removed != 1 {
		t.Fatalf("新增引用后只应删除第一个候选，实际 removed=%d", removed)
	}
	if _, err := os.Stat(CoverStorePath(first)); !os.IsNotExist(err) {
		t.Fatalf("第一个无引用封面应删除：%v", err)
	}
	if _, err := os.Stat(CoverStorePath(second)); err != nil {
		t.Fatalf("删除前新增的引用应保留文件：%v", err)
	}
}

// 慢速 os.Remove 在锁外等待时，不相关封面仍可写入；同路径 pin 会等待删除，
// 并最终返回 nil，绝不出现「pin 成功但文件已不存在」。
func TestCoverStoreGCDeleteAllowsOtherWriteAndRejectsLatePin(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	const oldHash = "33330000aaaabbbb"
	const newHash = "44440000ccccdddd"
	if err := os.MkdirAll(CoverStoreDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	oldPath := CoverStorePath(oldHash)
	if err := os.WriteFile(oldPath, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-24 * time.Hour)
	if err := os.Chtimes(oldPath, old, old); err != nil {
		t.Fatal(err)
	}

	removeStarted := make(chan struct{})
	releaseRemove := make(chan struct{})
	oldRemove := removeCoverFile
	removeCoverFile = func(p string) error {
		if p == oldPath {
			close(removeStarted)
			<-releaseRemove
		}
		return oldRemove(p)
	}
	defer func() { removeCoverFile = oldRemove }()
	type gcResult struct{ removed int }
	gcDone := make(chan gcResult, 1)
	go func() {
		_, removed, _, _ := CoverStoreGC(map[string]bool{}, map[string]bool{}, 0)
		gcDone <- gcResult{removed: removed}
	}()
	select {
	case <-removeStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("GC 没有进入删除钩子")
	}

	writeDone := make(chan error, 1)
	newPath := CoverStorePath(newHash)
	go func() { writeDone <- WriteCoverFileAtomic(newPath, []byte("new")) }()
	writeBlocked := false
	select {
	case err := <-writeDone:
		if err != nil {
			t.Fatalf("异路径封面写入失败：%v", err)
		}
	case <-time.After(2 * time.Second):
		writeBlocked = true
	}
	pinDone := make(chan func(), 1)
	go func() { pinDone <- PinCoverPath(oldPath) }()
	close(releaseRemove)
	if got := <-gcDone; got.removed != 1 {
		t.Fatalf("旧封面应删除一次，实际 %d", got.removed)
	}
	if writeBlocked {
		<-writeDone
		t.Fatal("异路径封面写入被另一文件的慢删除阻塞")
	}
	if unpin := <-pinDone; unpin != nil {
		unpin()
		t.Fatal("删除完成后 pin 不应成功")
	}
	if data, err := os.ReadFile(newPath); err != nil || string(data) != "new" {
		t.Fatalf("异路径新封面应完整保留：data=%q err=%v", data, err)
	}
}

// abort 在一个删除动作进行中变为 true 时，当前动作可以完成，后续候选必须保留。
func TestCoverStoreGCAbortDuringDeleteKeepsRemaining(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	const first = "55550000aaaabbbb"
	const second = "66660000ccccdddd"
	if err := os.MkdirAll(CoverStoreDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{first, second} {
		if err := os.WriteFile(CoverStorePath(h), []byte(h), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for h, age := range map[string]time.Duration{first: 48 * time.Hour, second: 24 * time.Hour} {
		at := time.Now().Add(-age)
		if err := os.Chtimes(CoverStorePath(h), at, at); err != nil {
			t.Fatal(err)
		}
	}
	aborted := false
	oldRemove := removeCoverFile
	removeCoverFile = func(p string) error {
		if p == CoverStorePath(first) {
			aborted = true
		}
		return oldRemove(p)
	}
	defer func() { removeCoverFile = oldRemove }()

	if _, removed, _, _ := CoverStoreGC(map[string]bool{}, map[string]bool{}, 0, func() bool { return aborted }); removed != 1 {
		t.Fatalf("abort 后不应继续删除后续候选，实际 removed=%d", removed)
	}
	if _, err := os.Stat(CoverStorePath(second)); err != nil {
		t.Fatalf("abort 后的候选应保留：%v", err)
	}
}

// 候选构建后文件被重新写入且 mtime 已更新时，不能仍按旧快照删除。
func TestCoverStoreGCRechecksFreshnessBeforeDelete(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()
	const first = "77770000aaaabbbb"
	const second = "88880000ccccdddd"
	if err := os.MkdirAll(CoverStoreDir(), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{first, second} {
		if err := os.WriteFile(CoverStorePath(h), []byte(h), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for h, age := range map[string]time.Duration{first: 48 * time.Hour, second: 24 * time.Hour} {
		at := time.Now().Add(-age)
		if err := os.Chtimes(CoverStorePath(h), at, at); err != nil {
			t.Fatal(err)
		}
	}
	oldRemove := removeCoverFile
	removeCoverFile = func(p string) error {
		if p == CoverStorePath(first) {
			now := time.Now()
			if err := os.Chtimes(CoverStorePath(second), now, now); err != nil {
				t.Errorf("刷新第二个候选 mtime 失败：%v", err)
			}
		}
		return oldRemove(p)
	}
	defer func() { removeCoverFile = oldRemove }()

	if _, removed, _, _ := CoverStoreGC(map[string]bool{}, map[string]bool{}, 0); removed != 1 {
		t.Fatalf("刷新后的第二个候选应保留，实际 removed=%d", removed)
	}
	if _, err := os.Stat(CoverStorePath(second)); err != nil {
		t.Fatalf("新鲜文件不应按旧候选快照删除：%v", err)
	}
}
