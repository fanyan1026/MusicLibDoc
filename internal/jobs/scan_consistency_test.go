package jobs

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// 回归：子目录读不了时，该子树下的旧记录不能被当作已删除。
func TestPreserveSkippedRecords(t *testing.T) {
	prev := map[string]interface{}{
		"a": core.Obj{"id": "a", "path": "/music/broken/01.flac", "manual": "keep"},
		"b": core.Obj{"id": "b", "path": "/music/ok/01.flac"},
		"c": core.Obj{"id": "c", "path": "/music/broken2/01.flac"},
	}
	tmap := map[string]interface{}{
		"b": core.Obj{"id": "b", "path": "/music/ok/01.flac"},
	}
	kept := PreserveSkippedRecords(prev, tmap, []string{"/music/broken"})
	if kept != 1 {
		t.Fatalf("应保留 1 首，实际 %d", kept)
	}
	if _, ok := tmap["a"]; !ok {
		t.Fatal("跳过目录下的曲目必须保留")
	}
	if _, ok := tmap["c"]; ok {
		t.Fatal("不在跳过目录下的曲目不能保留")
	}
	if core.Str(tmap["a"].(core.Obj)["manual"]) != "keep" {
		t.Fatal("保留的旧记录应连人工标记一起保留")
	}
}

// 回归：合并时删 cover_embedded 只能删副本，不能改当前库对象，
// 否则差集计算拿到的是被提前改过的旧值，写盘失败时内存也与磁盘不一致。
func TestMergeDoesNotMutateCurrentCoverEmbedded(t *testing.T) {
	curRec := core.Obj{"id": "x", "path": "/music/a/01.flac", "cover_embedded": "BASE64DATA"}
	nextRec := core.Obj{"id": "x", "path": "/music/a/01.flac", "cover_embedded": "BASE64DATA"}
	cur := core.Obj{"tracks": core.Obj{"x": curRec}}
	next := core.Obj{"tracks": core.Obj{"x": nextRec}}

	MergeScanWithCurrent(cur, next, 0)

	if _, has := curRec["cover_embedded"]; !has {
		t.Fatal("当前库对象不能被合并过程改动")
	}
	if nt, _ := next["tracks"].(core.Obj)["x"].(core.Obj); nt != nil {
		if _, has := nt["cover_embedded"]; has {
			t.Fatal("写入的新库记录应已去掉内嵌封面字段")
		}
	}
}

// 合并时「扫描开始后被改写」的曲目会整份复制当前记录，这条路径也不能把
// 内嵌封面带回新库；同时当前库对象依旧不能被改。
func TestMergeDropsCoverFromWholesaleCopiedRecord(t *testing.T) {
	curRec := core.Obj{"id": "y", "path": "/music/b/01.flac", "cover_embedded": "BASE64DATA", "edited_at": 100}
	nextRec := core.Obj{"id": "y", "path": "/music/b/01.flac"}
	cur := core.Obj{"tracks": core.Obj{"y": curRec}}
	next := core.Obj{"tracks": core.Obj{"y": nextRec}}

	MergeScanWithCurrent(cur, next, 50)

	if _, has := curRec["cover_embedded"]; !has {
		t.Fatal("当前库对象不能被合并过程改动")
	}
	nt, _ := next["tracks"].(core.Obj)["y"].(core.Obj)
	if nt == nil {
		t.Fatal("改写过的曲目应保留在当前结果里")
	}
	if _, has := nt["cover_embedded"]; has {
		t.Fatal("整份复制的记录也必须去掉 cover_embedded")
	}
}
