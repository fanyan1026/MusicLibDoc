package store

// 第二十四份审计：扫描期间版本漂移不应让每个 /api/library 都重建。

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestLibraryCacheGraceDuringVersionDrift(t *testing.T) {
	old := LibraryBuilder
	defer func() { LibraryBuilder = old }()

	var builds atomic.Int32
	LibraryBuilder = func() LibraryPayload {
		n := builds.Add(1)
		return LibraryPayload{"build": n}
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

// 构建期间曲库被写过：不能把旧快照标成构建结束时的 DataVersion，否则旧数据
// 会一直命中缓存直到 cacheMaxAge。宽限期内继续复用，宽限过后必须重建。
func TestLibraryCacheRebuildsAfterBuildDriftGrace(t *testing.T) {
	old := LibraryBuilder
	defer func() { LibraryBuilder = old }()

	var builds atomic.Int32
	LibraryBuilder = func() LibraryPayload {
		n := builds.Add(1)
		// 只在首次构建过程中模拟写入：构建开始时的版本快照已经落后。
		if n == 1 {
			dataVersion.Add(1)
		}
		return LibraryPayload{"build": n}
	}

	c := LibraryCache()
	c.Reset()
	if got := c.Get(); got == nil {
		t.Fatal("首次构建返回空视图")
	}
	if builds.Load() != 1 {
		t.Fatalf("首次构建次数异常：%d", builds.Load())
	}
	rev1 := c.Revision()
	// 宽限期内允许复用同一份快照，不因一次版本漂移立刻重建。
	if got := c.Get(); got == nil || builds.Load() != 1 {
		t.Fatalf("宽限期内应复用快照：builds=%d data=%v", builds.Load(), got)
	}

	time.Sleep(cacheDriftGrace + 200*time.Millisecond)
	if got := c.Get(); got == nil {
		t.Fatal("宽限期后的重建返回空视图")
	}
	if builds.Load() != 2 {
		t.Fatalf("宽限期过后必须重建，实际构建 %d 次", builds.Load())
	}
	if rev2 := c.Revision(); rev2 == rev1 {
		t.Fatalf("重建后 revision 必须变化，仍为 %q", rev1)
	}
	// 版本稳定后不应继续每请求重建。
	if got := c.Get(); got == nil || builds.Load() != 2 {
		t.Fatalf("版本稳定后应命中新缓存：builds=%d data=%v", builds.Load(), got)
	}
}
