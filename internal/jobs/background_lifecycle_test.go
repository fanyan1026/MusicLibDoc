package jobs

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 后台监听循环必须响应 ctx 取消并尽快退出，不能在优雅关闭时还睡满整个
// watchLoopIdle；重复启动仍需保持幂等，停止后再次启动可重新拉起。
func TestStartMusicWatcherContextStopsOnCancel(t *testing.T) {
	newTestManager(t)
	if err := store.SaveConfig(store.Obj{"watch": map[string]any{"enabled": false}}); err != nil {
		t.Fatalf("保存监听关闭配置失败：%v", err)
	}
	oldIdle := watchLoopIdle
	watchLoopIdle = time.Hour
	m := NewManager()
	t.Cleanup(func() {
		m.StopMusicWatcher()
		watchLoopIdle = oldIdle
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.StartMusicWatcherContext(ctx)
	m.watchMu.Lock()
	done := m.watchDone
	running := m.watchRunning
	m.watchMu.Unlock()
	if !running || done == nil {
		t.Fatal("StartMusicWatcherContext 应登记正在运行的监听循环")
	}
	// 幂等：已有循环时不启动第二个，也不应覆盖现有 done 通道。
	m.StartMusicWatcherContext(ctx)
	m.watchMu.Lock()
	sameDone := m.watchDone == done
	m.watchMu.Unlock()
	if !sameDone {
		t.Fatal("重复启动监听不应覆盖正在运行实例的完成通道")
	}

	start := time.Now()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("ctx 取消后监听循环应立即退出，不应等待 watchLoopIdle")
	}
	if time.Since(start) > time.Second {
		t.Fatalf("监听循环退出过慢：%v", time.Since(start))
	}
	m.watchMu.Lock()
	stillRunning := m.watchRunning
	m.watchMu.Unlock()
	if stillRunning {
		t.Fatal("监听循环退出后 watchRunning 应复位")
	}

	// 停止后允许重新启动，且 StopMusicWatcher 能等待新循环退出。
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	m.StartMusicWatcherContext(ctx2)
	m.watchMu.Lock()
	done2 := m.watchDone
	m.watchMu.Unlock()
	if done2 == nil {
		t.Fatal("停止后再次启动应建立新的监听循环")
	}
	rescanLoopMu.Lock()
	rescanUp := rescanRunning && rescanDone != nil
	rescanLoopMu.Unlock()
	if !rescanUp {
		t.Fatal("重启监听后应重新拉起补扫循环（消除旧 Once 盲区）")
	}
	m.StopMusicWatcher()
	select {
	case <-done2:
	default:
		t.Fatal("StopMusicWatcher 返回时新循环应已退出")
	}
	rescanLoopMu.Lock()
	stillRescanning := rescanRunning || rescanDone != nil
	rescanLoopMu.Unlock()
	if stillRescanning {
		t.Fatal("监听退出后补扫循环状态应复位")
	}
}

// 自动入库轮询在 ctx 取消或停止调用后退出，不能常驻到进程结束；
// 状态机保证运行中重复启动幂等，停止后可重新拉起。
func TestStopAutoIngestStopsPollingLoop(t *testing.T) {
	newTestManager(t)
	if err := store.SaveConfig(store.Obj{"organize": map[string]any{"auto_ingest": false}}); err != nil {
		t.Fatalf("保存自动入库关闭配置失败：%v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	Default.StartAutoIngestContext(ctx)
	cancel()
	returned := make(chan struct{})
	go func() {
		waitBackgroundDone(context.Background(), beginStopAutoIngest())
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(2 * time.Second):
		t.Fatal("取消自动入库轮询后停止操作不应阻塞")
	}
	// 再次停止应保持幂等，不重复等待已关闭的通道。
	if !waitBackgroundDone(context.Background(), beginStopAutoIngest()) {
		t.Fatal("已停止的自动入库轮询应可重复等待")
	}

	// 停止后重启：状态复位后重新拉起，再次停止仍能等待退出。
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	Default.StartAutoIngestContext(ctx2)
	autoIngestMu.Lock()
	restarted := autoIngestCancel != nil
	autoIngestMu.Unlock()
	if !restarted {
		t.Fatal("停止后再次启动应重新拉起轮询循环")
	}
	// 运行中重复启动仍是幂等 no-op，不能替换现有完成通道。
	autoIngestMu.Lock()
	beforeDone := autoIngestDone
	autoIngestMu.Unlock()
	Default.StartAutoIngestContext(context.Background())
	autoIngestMu.Lock()
	sameInstance := autoIngestCancel != nil && autoIngestDone == beforeDone
	autoIngestMu.Unlock()
	if !sameInstance {
		t.Fatal("运行中重复启动自动入库不应替换现有轮询实例")
	}
	if !waitBackgroundDone(context.Background(), beginStopAutoIngest()) {
		t.Fatal("再次停止自动入库轮询不应阻塞")
	}
	autoIngestMu.Lock()
	cleared := autoIngestCancel == nil && autoIngestDone == nil
	autoIngestMu.Unlock()
	if !cleared {
		t.Fatal("再次停止后状态应复位，允许下一次重启")
	}
}

// 取消中的自动入库轮次不能继续处理下一首或落位后续文件。
func TestAutoIngestRunStopsBetweenItemsWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := &autoIngestRun{
		ctx: ctx,
		res: &organize.CollectResult{Items: []organize.Item{{Src: "inbox/a.flac", Dst: "lib/a.flac"}}},
	}
	r.collectLoop()
	if r.processed != 0 || r.placed != 0 || r.skipped != 0 {
		t.Fatalf("取消后的轮次不应继续处理条目：processed=%d placed=%d skipped=%d", r.processed, r.placed, r.skipped)
	}
}

// 取消发生在已落位部分文件之后时，收尾仍要登记补扫目录，不能静默跳过；
// 关闭流程会把它持久化，下次启动继续消费。
func TestAutoIngestCanceledRunStillRegistersRescan(t *testing.T) {
	newTestManager(t)
	takeRescanDirs()
	t.Cleanup(func() { takeRescanDirs() })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	dir := filepath.Join(t.TempDir(), "lib", "album")
	r := &autoIngestRun{
		ctx:        ctx,
		placed:     1,
		res:        &organize.CollectResult{},
		rescanDirs: map[string]bool{dir: true},
	}
	r.collectLoop()
	r.finishRun()
	got := takeRescanDirs()
	if len(got) != 1 || got[0] != filepath.Clean(dir) {
		t.Fatalf("取消后的收尾仍应登记已落位目录，实际 %v", got)
	}
}

// 待补扫目录在关闭流程落盘，下次启动合并回队列；空队列会清掉提示文件。
func TestPersistRescanPendingRoundTrip(t *testing.T) {
	newTestManager(t)
	takeRescanDirs()
	t.Cleanup(func() {
		takeRescanDirs()
		_ = PersistRescanPending()
	})
	a := filepath.Join(t.TempDir(), "aa")
	b := filepath.Join(t.TempDir(), "bb")
	RequestRescan(" "+a+" ", b)
	if err := PersistRescanPending(); err != nil {
		t.Fatalf("持久化待补扫目录失败：%v", err)
	}
	// 内存队列已取空，模拟重启后从提示文件恢复。
	if dirs := takeRescanDirs(); len(dirs) != 2 {
		t.Fatalf("当前进程待补扫目录应有两项，实际 %v", dirs)
	}
	loadPersistedRescanDirs()
	got := takeRescanDirs()
	seen := map[string]bool{}
	for _, d := range got {
		seen[d] = true
	}
	if len(got) != 2 || !seen[filepath.Clean(a)] || !seen[filepath.Clean(b)] {
		t.Fatalf("重启后应恢复两项待补扫目录，实际 %v", got)
	}
	if err := PersistRescanPending(); err != nil {
		t.Fatalf("清空待补扫提示失败：%v", err)
	}
	if dirs := store.LoadRescanPendingDirs(); len(dirs) != 0 {
		t.Fatalf("空队列后提示文件应被清理，实际 %v", dirs)
	}
}

// 监听取消瞬间会话退出携带的未触发目录，外层循环在下一次判断前必须先登记
// 补扫队列，否则停服持久化看不到它，下次启动也不会补扫。
func TestRunMusicWatchLoopRegistersCarryOnCancel(t *testing.T) {
	newTestManager(t)
	takeRescanDirs()
	t.Cleanup(func() {
		takeRescanDirs()
		_ = PersistRescanPending()
	})
	dir := filepath.Join(t.TempDir(), "lib", "专辑")
	ctx, cancel := context.WithCancel(context.Background())
	m := NewManager()
	runMusicWatchLoop(ctx, m, func(context.Context, *Manager, []string) []string {
		cancel()
		return []string{dir}
	})
	if err := PersistRescanPending(); err != nil {
		t.Fatalf("持久化待补扫目录失败：%v", err)
	}
	persisted := store.LoadRescanPendingDirs()
	if len(persisted) != 1 || persisted[0] != filepath.Clean(dir) {
		t.Fatalf("取消退出时未触发的目录应进入持久化队列，实际 %v", persisted)
	}
	got := takeRescanDirs()
	if len(got) != 1 || got[0] != filepath.Clean(dir) {
		t.Fatalf("取消退出时应把 carry 目录登记到补扫队列，实际 %v", got)
	}
}

// 同进程停止监听后再启动只应合并一次磁盘提示；旧 rescan-pending.json
// 还在磁盘上时不能重复并入已经消费过的目录。
func TestEnsurePersistedRescanLoadedOnlyOnce(t *testing.T) {
	newTestManager(t)
	takeRescanDirs()
	rescanPersistLoadMu.Lock()
	oldLoaded := rescanPersistLoaded
	rescanPersistLoaded = false
	rescanPersistLoadMu.Unlock()
	t.Cleanup(func() {
		takeRescanDirs()
		_ = PersistRescanPending()
		rescanPersistLoadMu.Lock()
		rescanPersistLoaded = oldLoaded
		rescanPersistLoadMu.Unlock()
	})
	dir := filepath.Join(t.TempDir(), "lib", "专辑")
	RequestRescan(dir)
	if err := PersistRescanPending(); err != nil {
		t.Fatalf("持久化待补扫目录失败：%v", err)
	}
	if got := takeRescanDirs(); len(got) != 1 {
		t.Fatalf("清理内存队列失败，实际 %v", got)
	}
	ensurePersistedRescanLoaded()
	if got := takeRescanDirs(); len(got) != 1 || got[0] != filepath.Clean(dir) {
		t.Fatalf("首次拉起应合并磁盘提示，实际 %v", got)
	}
	// 提示文件仍在磁盘上，模拟同进程再次启动监听：不应重复合并。
	ensurePersistedRescanLoaded()
	if got := takeRescanDirs(); len(got) != 0 {
		t.Fatalf("同进程重启不应重复合并磁盘提示，实际 %v", got)
	}
}

// 有界停止：后台退出通道卡住时按 ctx 超时返回 false，不无限阻塞停服。
func TestStopBackgroundContextHonorsDeadline(t *testing.T) {
	m := &Manager{watchRunning: true, watchCancel: func() {}, watchDone: make(chan struct{})}
	defer close(m.watchDone)
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	start := time.Now()
	if m.StopBackgroundContext(ctx) {
		t.Fatal("后台循环未退出时应返回 false")
	}
	if elapsed := time.Since(start); elapsed < 25*time.Millisecond || elapsed > 2*time.Second {
		t.Fatalf("应在 ctx 时限附近返回，实际耗时 %v", elapsed)
	}
}

// 正常可退出的后台循环应让 StopBackgroundContext 返回 true 且立即收敛。
func TestStopBackgroundContextStopsWatcherPromptly(t *testing.T) {
	newTestManager(t)
	if err := store.SaveConfig(store.Obj{"watch": map[string]any{"enabled": false}}); err != nil {
		t.Fatalf("保存监听关闭配置失败：%v", err)
	}
	oldIdle := watchLoopIdle
	watchLoopIdle = time.Hour
	t.Cleanup(func() { watchLoopIdle = oldIdle })
	m := NewManager()
	m.StartMusicWatcherContext(context.Background())
	t.Cleanup(m.StopMusicWatcher)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	start := time.Now()
	if !m.StopBackgroundContext(ctx) {
		t.Fatal("后台循环应能在时限内退出")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("后台停止退出过慢：%v", elapsed)
	}
}
