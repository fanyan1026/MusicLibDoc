package fix

// 未知标记名必须在动 rec 之前就被拒：调用方收到 false 后不会落盘，
// 但内存里的记录已经被 flags_at 改脏，之后读到的值会和磁盘不一致。

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/scan"
)

func TestSetFlagUnknownNameDoesNotTouchRecord(t *testing.T) {
	rec := map[string]any{"id": "t1", "name": "歌", "flags_at": int64(100)}
	ok, code, _, _ := testSetFlag(rec, "bogus", true, false)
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
	rec := map[string]any{"id": "t2", "name": "歌"}
	// 取消标记这条路径无条件成功（不依赖曲目有没有歌词/双语证据）。
	ok, _, _, _ := testSetFlag(rec, "notbilingual", false, false)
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
		rec := map[string]any{"id": "t-" + name, "lrc_path": lrc, "issues": []interface{}{map[string]any{"code": "x"}}}
		ok, _, _, _ := testSetFlag(rec, name, true, true)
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
	rec := map[string]any{"id": "t3", "lrc_path": lrc}
	testSetFlag(rec, "perfect", true, false)
	if rec["perfect"] != true {
		t.Fatalf("非预检必须把标记写进 rec：%v", rec)
	}
}

// 占位歌词写入失败必须整条拒绝，不能先把 flags_at/manual/instrumental 写进 rec：
// 调用方（单曲/批量标记、任务落库）对失败记录不落盘，被改脏的内存记录会显示
// 「已标记纯音乐并清理歌词问题」，磁盘上却没有占位歌词。
func TestSetFlagInstrumentalWriteFailureLeavesRecordClean(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "song.flac")
	if err := os.WriteFile(audio, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 目标 .lrc 被同名目录占住，写入必然失败（不依赖平台权限位）。
	if err := os.Mkdir(filepath.Join(dir, "song.lrc"), 0o755); err != nil {
		t.Fatal(err)
	}
	rec := map[string]any{"id": "t1", "path": audio, "title": "song", "flags_at": int64(100),
		"issues": []interface{}{map[string]any{"code": "lyric_missing", "level": "high"}}}
	ok, code, _, _ := testSetFlag(rec, "instrumental", true, false)
	if ok || code != "flag_instrumental_placeholder_failed" {
		t.Fatalf("写入失败应拒绝标记：ok=%v code=%q", ok, code)
	}
	if got := rec["flags_at"]; got != int64(100) {
		t.Fatalf("失败时不该改 flags_at：%v", got)
	}
	if _, has := rec["manual"]; has {
		t.Fatalf("失败时不该写 manual：%v", rec["manual"])
	}
	if _, has := rec["instrumental"]; has {
		t.Fatalf("失败时不该置 instrumental：%v", rec["instrumental"])
	}
	if len(scan.IssueList(codec.TrackFromObj(rec))) != 1 {
		t.Fatalf("失败时不该清歌词问题：%+v", scan.IssueList(codec.TrackFromObj(rec)))
	}
}
