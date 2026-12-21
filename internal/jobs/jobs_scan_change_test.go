package jobs

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// reused 只是扫描内部标记，不能跟着记录一起写进曲库。
func TestChangeScanTracksStripsReusedMark(t *testing.T) {
	cur := core.Obj{"tracks": core.Obj{}}
	next := core.Obj{"tracks": core.Obj{
		"t1": core.Obj{"id": "t1", "title": "甲", "reused": true},
	}}
	ch := store.NewChange()
	changeScanTracks(cur, next, map[string]bool{}, ch)
	rec := ch.Tracks["t1"]
	if rec == nil {
		t.Fatal("新增曲目应写进变更集")
	}
	got := rec.ObjExact()
	if _, has := got["reused"]; has {
		t.Fatalf("内部标记 reused 不应入库：%#v", got)
	}
	if core.Str(got["title"]) != "甲" {
		t.Fatalf("剥离标记时改坏了记录：%#v", got)
	}
	// 原记录不能被就地改写（变更集是深拷贝，扫描结果仍要能用）。
	if _, has := next["tracks"].(core.Obj)["t1"].(core.Obj)["reused"]; !has {
		t.Fatal("剥离只应作用于变更集副本，不能改动扫描结果")
	}
}
