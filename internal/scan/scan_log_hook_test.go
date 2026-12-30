package scan

import (
	"strings"
	"sync"
	"testing"
)

// 本次扫描注入的日志钩子必须优先于包级 logFallback；未注入时回退包级 logFallback。
func TestScanLogfPrefersHookThenFallback(t *testing.T) {
	old := logFallback
	t.Cleanup(func() { logFallback = old })
	var global []string
	logFallback = func(level, msg string) { global = append(global, level+":"+msg) }

	var hookGot []string
	scanLogf(func(level, msg string) { hookGot = append(hookGot, level+":"+msg) }, "WARN", "hook")
	scanLogf(nil, "WARN", "fallback")
	if len(hookGot) != 1 || hookGot[0] != "WARN:hook" {
		t.Fatalf("注入钩子应只收到自己的消息，实际 %v", hookGot)
	}
	if len(global) != 1 || global[0] != "WARN:fallback" {
		t.Fatalf("钩子为 nil 时应回退包级 logFallback，实际 %v", global)
	}
}

// 扫描池的 panic 告警要走本次扫描的日志钩子，带任务 ID。
func TestGuardWorkerLogsThroughScanHook(t *testing.T) {
	p := newScanPool(nil, nil, nil, 1, nil, nil)
	var got []string
	p.logf = func(level, msg string) { got = append(got, level+":"+msg) }
	var wg sync.WaitGroup
	wg.Add(1)
	p.guardWorker("测试线程", &wg, func() { panic("boom") })
	wg.Wait()
	if !p.Incomplete() {
		t.Fatal("worker panic 后必须标记本次扫描残缺")
	}
	if len(got) != 1 || !strings.Contains(got[0], "测试线程") {
		t.Fatalf("panic 告警应通过扫描日志钩子发出，实际 %v", got)
	}
}
