package store

// 第二十四份审计：扫描期间版本漂移不应让每个 /api/library 都重建。

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestLibraryCacheGraceDuringVersionDrift(t *testing.T) {
	old := LibraryBuilder
	defer func() { LibraryBuilder = old }()

	var builds atomic.Int32
	LibraryBuilder = func() core.Obj {
		n := builds.Add(1)
		return core.Obj{"build": n}
	}

	c := LibraryCache()
	c.Reset()
	first := c.Get()
	if first == nil || builds.Load() != 1 {
		t.Fatalf("首次构建异常：builds=%d data=%v", builds.Load(), first)
	}

	// 模拟扫描过程中曲库被逐首写入：版本变了，但 2 秒宽限内应复用结果。
	dataVersion.Add(1)
	second := c.Get()
	if builds.Load() != 1 {
		t.Fatalf("宽限内不应重建，实际构建 %d 次", builds.Load())
	}
	if second == nil {
		t.Fatal("宽限内返回了空视图")
	}

	time.Sleep(cacheDriftGrace + 200*time.Millisecond)
	third := c.Get()
	if builds.Load() != 2 {
		t.Fatalf("宽限过后应重建一次，实际构建 %d 次", builds.Load())
	}
	if third == nil {
		t.Fatal("重建后返回了空视图")
	}
}

// 第二十五份审计 minor：构建期间曲库被写过，缓存必须按「构建完成后」的
// DataVersion 落 stamp。否则刚生成的快照一返回就过期，下一请求立刻重建，
// ETag 也一直停在构建前的旧值。
func TestLibraryCacheStampsVersionAfterBuild(t *testing.T) {
	old := LibraryBuilder
	defer func() { LibraryBuilder = old }()

	var builds atomic.Int32
	LibraryBuilder = func() core.Obj {
		n := builds.Add(1)
		// 模拟构建过程中扫描又写了一首：构建开始时读到的版本已经落后。
		dataVersion.Add(1)
		return core.Obj{"build": n}
	}

	c := LibraryCache()
	c.Reset()
	if got := c.Get(); got == nil {
		t.Fatal("首次构建返回空视图")
	}
	if builds.Load() != 1 {
		t.Fatalf("首次构建次数异常：%d", builds.Load())
	}
	// 构建期间版本变了 1 次；若 stamp 用构建前的版本，这次会再构建一遍。
	if got := c.Get(); got == nil {
		t.Fatal("第二次读取返回空视图")
	}
	if builds.Load() != 1 {
		t.Fatalf("构建后应 stamp 当前版本、不应立即重建，实际构建 %d 次", builds.Load())
	}
}
