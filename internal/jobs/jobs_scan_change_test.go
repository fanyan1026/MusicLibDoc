package jobs

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/library"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// reused 只是扫描内部标记，不能跟着记录一起写进曲库。
func TestReplaceDBWithTrackModelsStripsReusedMark(t *testing.T) {
	tempLibrary(t)
	next := model.LibraryFromObj(core.Obj{"tracks": core.Obj{
		"t1": core.Obj{"id": "t1", "title": "甲", "reused": true},
	}})
	if err := store.ReplaceDBWithTrackModels(next, next.TrackList(), nil, nil); err != nil {
		t.Fatalf("替换曲库失败：%v", err)
	}
	got := library.Tracks.Get("t1")
	if got == nil {
		t.Fatal("新增曲目应写进曲库")
	}
	if _, has := got["reused"]; has {
		t.Fatalf("内部标记 reused 不应入库：%#v", got)
	}
	if core.Str(got["title"]) != "甲" {
		t.Fatalf("剥离标记时改坏了记录：%#v", got)
	}
	// 原记录不能被就地改写（变更集是深拷贝，扫描结果仍要能用）。
	if _, has := next.Tracks["t1"].ObjExact()["reused"]; !has {
		t.Fatal("剥离只应作用于变更集副本，不能改动扫描结果")
	}
}
