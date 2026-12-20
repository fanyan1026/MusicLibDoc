package scan

// 扫描池的 panic 记账（r22 P3-08）：worker 崩掉只记日志时，那一首不会投结果，
// 合并阶段会被当成「扫描时已经不存在」而删掉；这里保证崩溃会被记成残缺结果。

import (
	"sync"
	"testing"
)

func TestGuardWorkerCountsPanic(t *testing.T) {
	c := &scanCtx{}
	var wg sync.WaitGroup
	wg.Add(1)
	c.guardWorker("测试线程", &wg, func() { panic("boom") })
	wg.Wait()
	if !c.poolIncomplete() {
		t.Fatal("worker panic 后必须标记本次扫描残缺")
	}
}

func TestGuardWorkerNormalPathStaysComplete(t *testing.T) {
	c := &scanCtx{}
	var wg sync.WaitGroup
	wg.Add(1)
	done := false
	c.guardWorker("测试线程", &wg, func() { done = true })
	wg.Wait()
	if !done || c.poolIncomplete() {
		t.Fatalf("正常退出不应标残缺：done=%v incomplete=%v", done, c.poolIncomplete())
	}
}
