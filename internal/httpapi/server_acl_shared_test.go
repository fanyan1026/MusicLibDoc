package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/trimapi"
)

func resetACLGate(t *testing.T) {
	t.Helper()
	aclGate.Lock()
	aclGate.m = nil
	aclGate.lastD = time.Time{}
	aclGate.lastW = time.Time{}
	aclGate.Unlock()
	sharedRootsCache.Lock()
	sharedRootsCache.roots = nil
	sharedRootsCache.expires = time.Time{}
	sharedRootsCache.loaded = false
	sharedRootsCache.inflight = nil
	sharedRootsCache.Unlock()
}

// mockACL 在测试期间替换所有 ACL 相关钩子，并在结束时还原。
func mockACL(t *testing.T, roots []string, allow bool) {
	t.Helper()
	oldAvail, oldCheck, oldShared, oldEnv := trimAPIAvailable, checkUserACL, getSharedFolders, authorizedPathEnv
	trimAPIAvailable = func() bool { return true }
	checkUserACL = func(_ context.Context, uid int, paths []string) ([]trimapi.ACL, error) {
		return []trimapi.ACL{{Path: paths[0], Readable: allow}}, nil
	}
	getSharedFolders = func(context.Context) ([]string, error) { return roots, nil }
	authorizedPathEnv = func() []string { return nil }
	resetACLGate(t)
	t.Cleanup(func() {
		trimAPIAvailable, checkUserACL, getSharedFolders, authorizedPathEnv = oldAvail, oldCheck, oldShared, oldEnv
		resetACLGate(t)
	})
}

func gatewayUserReq(userID string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/api/lyrics?track=1", nil)
	r = r.WithContext(context.WithValue(r.Context(), gatewayCtxKey{}, true))
	r.Header.Set("X-Trim-Userid", userID)
	return r
}

func TestSharedRootListCachesEmptyResult(t *testing.T) {
	oldShared, oldEnv := getSharedFolders, authorizedPathEnv
	t.Cleanup(func() { getSharedFolders, authorizedPathEnv = oldShared, oldEnv; resetACLGate(t) })
	calls := 0
	getSharedFolders = func(context.Context) ([]string, error) { calls++; return nil, nil }
	authorizedPathEnv = func() []string { return nil }
	resetACLGate(t)

	for i := 0; i < 3; i++ {
		roots, ok := sharedRootList(context.Background())
		if !ok || len(roots) != 0 {
			t.Fatalf("没有共享授权目录时应返回空且结果可信，得到 %v ok=%v", roots, ok)
		}
	}
	if calls != 1 {
		t.Fatalf("空结果也应缓存，getSharedAccessibleFolders 应只调 1 次，实际 %d 次", calls)
	}
}

// 官方 API 成功返回空列表是权威结果：即使环境变量里还有值，也不能继续拿来
// 给普通用户兜底；否则应用私有授权目录会被误当成「所有用户共享目录」。
func TestSharedRootListAPIEmptyDoesNotFallbackEnv(t *testing.T) {
	oldShared, oldEnv := getSharedFolders, authorizedPathEnv
	t.Cleanup(func() { getSharedFolders, authorizedPathEnv = oldShared, oldEnv; resetACLGate(t) })
	share := filepath.ToSlash(t.TempDir())
	envCalls := 0
	getSharedFolders = func(context.Context) ([]string, error) { return nil, nil }
	authorizedPathEnv = func() []string { envCalls++; return []string{share} }
	resetACLGate(t)

	roots, ok := sharedRootList(context.Background())
	if !ok || len(roots) != 0 {
		t.Fatalf("API 成功返回空列表应直接作为可信空结果：got=%v ok=%v", roots, ok)
	}
	if envCalls != 0 {
		t.Fatalf("API 成功返回空列表时不应回退环境变量，实际调用 %d 次", envCalls)
	}
	sharedRootsCache.Lock()
	loaded := sharedRootsCache.loaded
	sharedRootsCache.Unlock()
	if !loaded {
		t.Fatal("API 成功返回的空结果应写入缓存")
	}
}

type sharedRootCtxKey struct{}

// sharedRootList 必须把请求 ctx 透传给网关调用，客户端断开后能取消等待。
func TestSharedRootListPassesContext(t *testing.T) {
	oldShared, oldEnv := getSharedFolders, authorizedPathEnv
	t.Cleanup(func() { getSharedFolders, authorizedPathEnv = oldShared, oldEnv; resetACLGate(t) })
	got := false
	getSharedFolders = func(ctx context.Context) ([]string, error) {
		got = ctx.Value(sharedRootCtxKey{}) == "request"
		return nil, nil
	}
	authorizedPathEnv = func() []string { return nil }
	resetACLGate(t)

	ctx := context.WithValue(context.Background(), sharedRootCtxKey{}, "request")
	_, _ = sharedRootList(ctx)
	if !got {
		t.Fatal("sharedRootList 应把调用方 ctx 传给 getSharedAccessibleFolders")
	}
}

// 请求 ctx 已取消时 getSharedFolders 返回的降级结果只能用于本次请求，
// 不能写进全局缓存，否则后续 5 分钟内其他用户会被误判 403。
func TestSharedRootListCanceledContextDoesNotCacheFallback(t *testing.T) {
	oldShared, oldEnv := getSharedFolders, authorizedPathEnv
	t.Cleanup(func() { getSharedFolders, authorizedPathEnv = oldShared, oldEnv; resetACLGate(t) })
	share := filepath.ToSlash(t.TempDir())
	getSharedFolders = func(ctx context.Context) ([]string, error) { return nil, ctx.Err() }
	authorizedPathEnv = func() []string { return []string{share} }
	resetACLGate(t)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	roots, ok := sharedRootList(ctx)
	if len(roots) != 1 || roots[0] != share {
		t.Fatalf("取消请求应能看到本次降级目录，实际 %v", roots)
	}
	if ok {
		t.Fatal("取消请求的共享目录结果不应标记为可信")
	}
	sharedRootsCache.Lock()
	loaded := sharedRootsCache.loaded
	sharedRootsCache.Unlock()
	if loaded {
		t.Fatal("取消请求的降级结果不应写入共享目录缓存")
	}
}

// 网关查询失败后的环境变量降级只能用于本次请求，不能写进 5 分钟全局缓存；
// 网关恢复后下一次请求必须立即重新查询并使用新的共享目录。
func TestSharedRootListAPIErrorFallbackNotCached(t *testing.T) {
	oldShared, oldEnv := getSharedFolders, authorizedPathEnv
	t.Cleanup(func() { getSharedFolders, authorizedPathEnv = oldShared, oldEnv; resetACLGate(t) })
	fallback := filepath.ToSlash(t.TempDir())
	recovered := filepath.ToSlash(t.TempDir())
	calls := 0
	getSharedFolders = func(context.Context) ([]string, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("gateway unavailable")
		}
		return []string{recovered}, nil
	}
	authorizedPathEnv = func() []string { return []string{fallback} }
	resetACLGate(t)

	roots, ok := sharedRootList(context.Background())
	if !ok || len(roots) != 1 || roots[0] != fallback {
		t.Fatalf("API 失败时应回退环境变量用于本次请求：got=%v ok=%v", roots, ok)
	}
	sharedRootsCache.Lock()
	loaded := sharedRootsCache.loaded
	sharedRootsCache.Unlock()
	if loaded {
		t.Fatal("API 查询失败的环境变量降级不应写入共享目录缓存")
	}
	roots, ok = sharedRootList(context.Background())
	if !ok || len(roots) != 1 || roots[0] != recovered || calls != 2 {
		t.Fatalf("网关恢复后应立即重新查询并使用新目录：got=%v ok=%v calls=%d", roots, ok, calls)
	}
}

// API 失败且没有环境变量兜底时不能把空结果当作可信并缓存 5 分钟，
// 否则网关恢复前所有普通用户的共享目录 OS 兜底都会持续失效。
func TestSharedRootListAPIErrorEmptyFallbackNotCached(t *testing.T) {
	oldShared, oldEnv := getSharedFolders, authorizedPathEnv
	t.Cleanup(func() { getSharedFolders, authorizedPathEnv = oldShared, oldEnv; resetACLGate(t) })
	recovered := filepath.ToSlash(t.TempDir())
	calls := 0
	getSharedFolders = func(context.Context) ([]string, error) {
		calls++
		if calls == 1 {
			return nil, errors.New("gateway unavailable")
		}
		return []string{recovered}, nil
	}
	authorizedPathEnv = func() []string { return nil }
	resetACLGate(t)

	roots, ok := sharedRootList(context.Background())
	if ok || len(roots) != 0 {
		t.Fatalf("API 失败且无环境变量兜底时不应视为可信结果：got=%v ok=%v", roots, ok)
	}
	sharedRootsCache.Lock()
	loaded := sharedRootsCache.loaded
	sharedRootsCache.Unlock()
	if loaded {
		t.Fatal("API 查询失败的空降级结果不应写入共享目录缓存")
	}
	roots, ok = sharedRootList(context.Background())
	if !ok || len(roots) != 1 || roots[0] != recovered || calls != 2 {
		t.Fatalf("网关恢复后应重新查询并拿到共享目录：got=%v ok=%v calls=%d", roots, ok, calls)
	}
}

// 共享授权目录下的文件：checkUserACL 返回兜底 false，但应用进程 OS 层可读 → 应放行。
// 这正是飞牛「共享授权目录不区分用户、ACL 按用户误判」的场景。
func TestACLSharedRootFallsBackToOSRead(t *testing.T) {
	dir := filepath.ToSlash(t.TempDir())
	f := filepath.Join(dir, "a.flac")
	if err := os.WriteFile(f, []byte("fLaC"), 0o644); err != nil {
		t.Fatal(err)
	}
	mockACL(t, []string{dir}, false)

	if !aclAllows(gatewayUserReq("1000"), f) {
		t.Fatal("共享授权目录内、OS 可读的文件，checkUserACL 兜底 false 时应放行")
	}
}

// 非共享授权目录：checkUserACL 返回 false 时仍按官方要求拦截，不能越权。
func TestACLNonSharedRootStillDenies(t *testing.T) {
	dir := filepath.ToSlash(t.TempDir())
	f := filepath.Join(dir, "a.flac")
	if err := os.WriteFile(f, []byte("fLaC"), 0o644); err != nil {
		t.Fatal(err)
	}
	otherRoot := filepath.ToSlash(t.TempDir())
	mockACL(t, []string{otherRoot}, false)

	if aclAllows(gatewayUserReq("1001"), f) {
		t.Fatal("非共享授权目录内，checkUserACL 返回 false 时必须拦截")
	}
}

// 共享授权目录下但文件已不存在：不能因为「在共享目录内」就无条件放行。
func TestACLSharedRootMissingFileStillDenies(t *testing.T) {
	dir := filepath.ToSlash(t.TempDir())
	missing := filepath.Join(dir, "gone.flac")
	mockACL(t, []string{dir}, false)

	if aclAllows(gatewayUserReq("1001"), missing) {
		t.Fatal("共享授权目录内但不存在的路径不应放行")
	}
}

// 第一次请求 ctx 取消、网关返回不可读且共享根为空时，不能把 deny 写进缓存；
// 第二个正常请求必须重新查询 ACL，并在共享根可读时放行。
func TestACLCanceledRequestDoesNotPoisonDenyCache(t *testing.T) {
	dir := filepath.ToSlash(t.TempDir())
	f := filepath.Join(dir, "a.flac")
	if err := os.WriteFile(f, []byte("fLaC"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldAvail, oldCheck, oldShared, oldEnv := trimAPIAvailable, checkUserACL, getSharedFolders, authorizedPathEnv
	t.Cleanup(func() {
		trimAPIAvailable, checkUserACL, getSharedFolders, authorizedPathEnv = oldAvail, oldCheck, oldShared, oldEnv
		resetACLGate(t)
	})
	trimAPIAvailable = func() bool { return true }
	calls := 0
	checkUserACL = func(_ context.Context, uid int, paths []string) ([]trimapi.ACL, error) {
		calls++
		return []trimapi.ACL{{Path: paths[0], Readable: false}}, nil
	}
	getSharedFolders = func(ctx context.Context) ([]string, error) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return []string{dir}, nil
	}
	authorizedPathEnv = func() []string { return nil }
	resetACLGate(t)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	canceledReq := httptest.NewRequest(http.MethodGet, "/api/lyrics?track=1", nil)
	canceledReq = canceledReq.WithContext(context.WithValue(ctx, gatewayCtxKey{}, true))
	canceledReq.Header.Set("X-Trim-Userid", "1001")
	if aclAllows(canceledReq, f) {
		t.Fatal("取消请求没有可信共享根，不应放行")
	}
	if !aclAllows(gatewayUserReq("1001"), f) {
		t.Fatal("正常请求应重新查询并在共享根内放行，不能被前一次取消请求的 deny 污染")
	}
	if calls < 2 {
		t.Fatalf("正常请求应重新调用 checkUserACL，实际仅调用 %d 次", calls)
	}
}

func TestSharedRootListSingleflightConcurrentRequests(t *testing.T) {
	oldShared, oldEnv := getSharedFolders, authorizedPathEnv
	t.Cleanup(func() { getSharedFolders, authorizedPathEnv = oldShared, oldEnv; resetACLGate(t) })
	var calls int32
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	base := t.TempDir()
	music := filepath.ToSlash(filepath.Join(base, "music"))
	photo := filepath.ToSlash(filepath.Join(base, "photo"))
	getSharedFolders = func(context.Context) ([]string, error) {
		atomic.AddInt32(&calls, 1)
		entered <- struct{}{}
		<-release
		return []string{music + "/", photo}, nil
	}
	authorizedPathEnv = func() []string { return nil }
	resetACLGate(t)

	var wg sync.WaitGroup
	results := make([][]string, 6)
	oks := make([]bool, 6)
	start := make(chan struct{})
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results[i], oks[i] = sharedRootList(context.Background())
		}(i)
	}
	close(start)
	<-entered
	time.Sleep(30 * time.Millisecond)
	close(release)
	wg.Wait()
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("并发未命中缓存时应只请求网关一次，实际 %d 次", got)
	}
	for i := range results {
		if !oks[i] || len(results[i]) != 2 || results[i][0] != music {
			t.Fatalf("并发请求 %d 应共享同一结果，得到 %v ok=%v", i, results[i], oks[i])
		}
	}
}

func TestSharedRootListCanceledLeaderDoesNotPoisonWaiter(t *testing.T) {
	oldShared, oldEnv := getSharedFolders, authorizedPathEnv
	t.Cleanup(func() { getSharedFolders, authorizedPathEnv = oldShared, oldEnv; resetACLGate(t) })
	firstEntered := make(chan struct{})
	releaseFirst := make(chan struct{})
	var calls int32
	recovered := filepath.ToSlash(filepath.Join(t.TempDir(), "recovered"))
	fallback := filepath.ToSlash(filepath.Join(t.TempDir(), "fallback"))
	getSharedFolders = func(ctx context.Context) ([]string, error) {
		n := atomic.AddInt32(&calls, 1)
		if n == 1 {
			close(firstEntered)
			<-releaseFirst
			return nil, ctx.Err()
		}
		return []string{recovered}, nil
	}
	authorizedPathEnv = func() []string { return []string{fallback} }
	resetACLGate(t)

	leaderCtx, cancel := context.WithCancel(context.Background())
	cancel()
	type result struct {
		roots []string
		ok    bool
	}
	leaderDone := make(chan result, 1)
	go func() {
		roots, ok := sharedRootList(leaderCtx)
		leaderDone <- result{roots, ok}
	}()
	<-firstEntered

	waiterDone := make(chan result, 1)
	go func() {
		roots, ok := sharedRootList(context.Background())
		waiterDone <- result{roots, ok}
	}()
	time.Sleep(30 * time.Millisecond)
	close(releaseFirst)

	leader := <-leaderDone
	if leader.ok || len(leader.roots) != 1 || leader.roots[0] != fallback {
		t.Fatalf("取消的发起者应返回降级目录且不可信：%v ok=%v", leader.roots, leader.ok)
	}
	waiter := <-waiterDone
	if !waiter.ok || len(waiter.roots) != 1 || waiter.roots[0] != recovered {
		t.Fatalf("等待者不应被已取消发起者污染，应重试并拿到恢复结果：%v ok=%v", waiter.roots, waiter.ok)
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("取消发起者后等待者应重新请求一次，实际网关调用 %d 次", got)
	}
}
