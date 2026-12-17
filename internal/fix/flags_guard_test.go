package fix

// 未知标记名必须在动 rec 之前就被拒：调用方收到 false 后不会落盘，
// 但内存里的记录已经被 flags_at 改脏，之后读到的值会和磁盘不一致。

import (
	"os"
	"path/filepath"
	"testing"
)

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
	ok, _, _, _ := SetFlag(rec, "notbilingual", false, false)
	if !ok {
		t.Fatalf("取消非双语标记应被接受")
	}
	if _, has := rec["flags_at"]; !has {
		t.Fatalf("接受的标记应写入 flags_at")
	}
}

// dry_run 只做预检：三个分支都会写 flags_at / manual / issues，必须只落在一个
// 副本上，否则接口回显「已处理」、内存记录也变成已处理，但磁盘上什么都没写。
func TestSetFlagDryRunDoesNotMutateRecord(t *testing.T) {
	dir := t.TempDir()
	lrc := filepath.Join(dir, "a.lrc")
	if err := os.WriteFile(lrc, []byte("[00:01.00]一句\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"perfect", "notbilingual"} {
		rec := Obj{"id": "t-" + name, "lrc_path": lrc, "issues": []interface{}{Obj{"code": "x"}}}
		ok, _, _, _ := SetFlag(rec, name, true, true)
		if !ok {
			t.Fatalf("%s 预检应返回成功", name)
		}
		if _, has := rec["flags_at"]; has {
			t.Fatalf("%s 预检改了内存记录的 flags_at：%v", name, rec["flags_at"])
		}
		if _, has := rec["manual"]; has {
			t.Fatalf("%s 预检写了 manual：%v", name, rec["manual"])
		}
		if _, has := rec[name]; has {
			t.Fatalf("%s 预检改了内存记录的 %s：%v", name, name, rec[name])
		}
	}
	// 真正落盘的那次仍然要改 rec（调用方据此写库）
	rec := Obj{"id": "t3", "lrc_path": lrc}
	SetFlag(rec, "perfect", true, false)
	if rec["perfect"] != true {
		t.Fatalf("非预检必须把标记写进 rec：%v", rec)
	}
}
