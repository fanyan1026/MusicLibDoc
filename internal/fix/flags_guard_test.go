package fix

// 未知标记名必须在动 rec 之前就被拒：调用方收到 false 后不会落盘，
// 但内存里的记录已经被 flags_at 改脏，之后读到的值会和磁盘不一致。

import "testing"

func TestSetFlagUnknownNameDoesNotTouchRecord(t *testing.T) {
	rec := Obj{"id": "t1", "name": "歌", "flags_at": int64(100)}
	ok, code, _, _ := SetFlag(rec, "bogus", true, false)
	if ok {
		t.Fatalf("未知标记不该返回成功")
	}
	if code != "flag_unknown" {
		t.Fatalf("错误码是 %q，想要 flag_unknown", code)
	}
	if got := rec["flags_at"]; got != int64(100) {
		t.Fatalf("未知标记改了记录的 flags_at：%v", got)
	}
	if _, has := rec["manual"]; has {
		t.Fatalf("未知标记写了 manual：%v", rec["manual"])
	}
}

func TestSetFlagKnownNameStampsRecord(t *testing.T) {
	rec := Obj{"id": "t2", "name": "歌"}
	// 取消标记这条路径无条件成功（不依赖曲目有没有歌词/双语证据）。
	ok, _, _, _ := SetFlag(rec, "notbilingual", false, true)
	if !ok {
		t.Fatalf("取消非双语标记应被接受")
	}
	if _, has := rec["flags_at"]; !has {
		t.Fatalf("接受的标记应写入 flags_at")
	}
}
