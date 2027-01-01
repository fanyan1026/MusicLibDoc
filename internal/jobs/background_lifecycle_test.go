package jobs

import (
	"context"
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
	m.StopMusicWatcher()
	select {
	case <-done2:
	default:
		t.Fatal("StopMusicWatcher 返回时新循环应已退出")
	}
}

// 自动入库轮询在 ctx 取消或 StopAutoIngest 调用后退出，不能常驻到进程结束。
// sync.Once 保证全进程只有一个轮询，测试只断言停止不会卡住且重复调用幂等。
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
		StopAutoIngest()
		close(returned)
	}()
	select {
	case <-returned:
	case <-time.After(2 * time.Second):
		t.Fatal("取消自动入库轮询后停止操作不应阻塞")
	}
	// 再次停止应保持幂等，不重复等待已关闭的通道。
	StopAutoIngest()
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
