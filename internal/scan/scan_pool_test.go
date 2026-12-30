package scan

// 扫描池的 panic 记账与“每个文件只交给一个 worker”不变量。
// worker 崩掉只记日志时，那一首不会投结果，合并阶段会被当成「扫描时已经
// 不存在」而删掉；这里保证崩溃会被记成残缺结果。

import (
	"sync"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"testing"
)

func TestGuardWorkerCountsPanic(t *testing.T) {
	p := newScanPool(nil, nil, nil, 1, nil, nil)
	var wg sync.WaitGroup
	wg.Add(1)
	p.guardWorker("测试线程", &wg, func() { panic("boom") })
	wg.Wait()
	if !p.Incomplete() {
		t.Fatal("worker panic 后必须标记本次扫描残缺")
	}
}

func TestGuardWorkerNormalPathStaysComplete(t *testing.T) {
	p := newScanPool(nil, nil, nil, 1, nil, nil)
	var wg sync.WaitGroup
	wg.Add(1)
	done := false
	p.guardWorker("测试线程", &wg, func() { done = true })
	wg.Wait()
	if !done || p.Incomplete() {
		t.Fatalf("正常退出不应标残缺：done=%v incomplete=%v", done, p.Incomplete())
	}
}

type recordAnalyzer struct {
	mu   sync.Mutex
	seen map[string]int
}

func (a *recordAnalyzer) fastReuse(scanJob) (model.Track, string, bool) {
	return model.Track{}, "", false
}

func (a *recordAnalyzer) process(j scanJob) (model.Track, string) {
	a.mu.Lock()
	if a.seen == nil {
		a.seen = map[string]int{}
	}
	a.seen[j.path]++
	a.mu.Unlock()
	return codec.TrackFromObj(map[string]any{"id": j.path, "path": j.path}), ""
}

// 喂料只按 pending 顺序发一次；worker 并发处理，但同一路径不能被两个 worker
// 同时拿到。这里用 4 个 worker 处理 64 个路径，断言每个路径恰好一次。
func TestPoolProcessesEveryPathExactlyOnce(t *testing.T) {
	analyzer := &recordAnalyzer{}
	p := newScanPool(analyzer, nil, nil, 4, nil, nil)
	paths := make([]string, 64)
	for i := range paths {
		paths[i] = "/music/" + string(rune('a'+i%26)) + "-" + string(rune('a'+i/26))
	}
	got := map[string]int{}
	p.Run(paths, func(j scanJob) {
		got[j.path]++
	})
	if p.Incomplete() {
		t.Fatal("正常池不应标残缺")
	}
	for _, path := range paths {
		if analyzer.seen[path] != 1 || got[path] != 1 {
			t.Fatalf("路径 %s 处理次数=%d 结果次数=%d", path, analyzer.seen[path], got[path])
		}
	}
}

func TestPoolCancelClosesResultsWithoutLeaks(t *testing.T) {
	p := newScanPool(&recordAnalyzer{}, nil, func() bool { return true }, 2, nil, nil)
	got := 0
	p.Run([]string{"/music/a.flac", "/music/b.flac"}, func(scanJob) { got++ })
	if got != 0 {
		t.Fatalf("取消后不应产生结果，实际 %d", got)
	}
	if p.Incomplete() {
		t.Fatal("主动取消不应被当成 worker 残缺")
	}
}

func TestPoolOnResultPanicCountsIncomplete(t *testing.T) {
	p := newScanPool(&recordAnalyzer{}, nil, nil, 2, nil, nil)
	got := 0
	p.Run([]string{"/music/a.flac", "/music/b.flac"}, func(scanJob) {
		got++
		panic("callback boom")
	})
	if got != 2 || !p.Incomplete() {
		t.Fatalf("回调 panic 不应中断结果消费且要标残缺：got=%d incomplete=%v", got, p.Incomplete())
	}
}
