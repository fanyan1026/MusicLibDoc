package atomicfs

import (
	"os"
	"testing"
)

func TestDirVisitSetMixedIdentityFallback(t *testing.T) {
	dir1 := t.TempDir()
	dir2 := t.TempDir()
	info1, err := os.Stat(dir1)
	if err != nil {
		t.Fatal(err)
	}
	info2, err := os.Stat(dir2)
	if err != nil {
		t.Fatal(err)
	}
	id1, hasID := DirIDOf(dir1, info1)
	if !hasID {
		t.Skip("当前平台或临时目录读不到目录文件标识，无法覆盖混合路径")
	}

	// 先按 ID 登记，再用无法读取 ID 的路径查重：必须与已登记的 ID 项比较。
	first := NewDirVisitSet()
	visit, dup := first.Check(dir1, info1)
	if dup || !visit.byID {
		t.Fatalf("首次目录不应判重且应拿到 ID：%+v dup=%v", visit, dup)
	}
	first.Record(visit)
	if _, dup := first.checkWithID(info1, DirID{}, false); !dup {
		t.Fatal("ID 已登记时，后续 ID 读取失败仍应判为重复")
	}

	// 先按无法读取 ID 的回退项登记，再走 ID 成功路径：必须回查 infos 判重。
	second := NewDirVisitSet()
	second.Record(DirVisit{info: info1})
	if _, dup := second.checkWithID(info1, id1, true); !dup {
		t.Fatal("回退登记后，后续 ID 成功路径仍应判为重复")
	}
	if _, dup := second.checkWithID(info2, id1, true); dup {
		t.Fatal("不同目录不应被混合比较误判为重复")
	}
}
