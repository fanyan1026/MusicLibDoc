package store

import (
	"testing"
)

func TestLibraryCacheRevisionChangesOnReset(t *testing.T) {
	old := LibraryCache().SetLibraryBuilder(nil)
	defer func() { LibraryCache().SetLibraryBuilder(old) }()

	LibraryCache().SetLibraryBuilder(func() LibraryPayload { return LibraryPayload{"albums": []map[string]any{}, "n": 1} })

	c := LibraryCache()
	c.Reset()
	c.Get() // 触发一次构建，version 记为当前 DataVersion
	r1 := c.Revision()
	if r1 == "" {
		t.Fatal("Revision 不应为空")
	}

	// Reset 但内容未变：仍必须换标签，否则浏览器会拿着旧缓存不放
	c.Reset()
	r2 := c.Revision()
	if r1 == r2 {
		t.Fatalf("Reset 之后 Revision 未变化：%s", r1)
	}

	// 再次构建后标签继续有效且稳定
	c.Get()
	r3 := c.Revision()
	c.Get()
	r4 := c.Revision()
	if r3 != r4 {
		t.Fatalf("同一份内容两次读取的 Revision 不一致：%s vs %s", r3, r4)
	}
}

func TestLibraryCacheSkeletonWithRevision(t *testing.T) {
	old := LibraryCache().SetSkeletonBuilder(nil)
	defer func() { LibraryCache().SetSkeletonBuilder(old) }()
	calls := 0
	LibraryCache().SetSkeletonBuilder(func(compact bool) LibraryPayload {
		calls++
		return LibraryPayload{"compact": compact}
	})
	c := LibraryCache()
	c.Reset()
	d1, r1, ok := c.SkeletonWithRevision(true)
	if !ok || calls != 1 || d1["compact"] != true {
		t.Fatalf("首次骨架构建结果不对：ok=%v calls=%d data=%v", ok, calls, d1)
	}
	d2, r2, ok := c.SkeletonWithRevision(true)
	if !ok || calls != 1 || r2 != r1 || d2["compact"] != true {
		t.Fatalf("同版本骨架应命中缓存：ok=%v calls=%d rev=%s/%s", ok, calls, r1, r2)
	}
	c.Reset()
	_, r3, ok := c.SkeletonWithRevision(true)
	if !ok || calls != 2 || r3 == r1 {
		t.Fatalf("Reset 后骨架缓存应失效：ok=%v calls=%d rev=%s/%s", ok, calls, r1, r3)
	}
}
