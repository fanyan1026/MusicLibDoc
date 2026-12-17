package store

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestLibraryCacheRevisionChangesOnReset(t *testing.T) {
	old := LibraryBuilder
	defer func() { LibraryBuilder = old }()

	LibraryBuilder = func() core.Obj { return core.Obj{"albums": []core.Obj{}, "n": 1} }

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
