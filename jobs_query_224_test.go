package main

import "testing"

func TestMergeTrackSaveKeepsCurrentManualWhenTaskDidNotTouchIt(t *testing.T) {
	base := Obj{"id": "a", "manual": Obj{"done": false}, "album": "旧专辑", "lrc_path": "/old.lrc"}
	next := Obj{"id": "a", "manual": Obj{"done": false}, "album": "旧专辑", "lrc_path": "/new.lrc"}
	cur := Obj{"id": "a", "manual": Obj{"done": true, "by": "user"}, "album": "用户改过的专辑", "lrc_path": "/old.lrc"}

	got := mergeTrackSave(base, next, cur)
	if got["lrc_path"] != "/new.lrc" {
		t.Fatalf("任务修改的歌词路径应生效：%v", got)
	}
	manual, _ := got["manual"].(Obj)
	if manual["done"] != true {
		t.Fatalf("任务未改动 manual，应保留运行期间用户标记：%v", got)
	}
	if got["album"] != "用户改过的专辑" {
		t.Fatalf("任务未改动 album，应保留用户新改的专辑：%v", got)
	}
}

func TestMergeTrackSaveUsesTaskValueWhenTaskChangedIt(t *testing.T) {
	base := Obj{"id": "a", "perfect": false}
	next := Obj{"id": "a", "perfect": true}
	cur := Obj{"id": "a", "perfect": false, "verify": Obj{"status": "ok"}}
	got := mergeTrackSave(base, next, cur)
	if got["perfect"] != true {
		t.Fatalf("任务主动改动的字段应采用任务值：%v", got)
	}
	if _, ok := got["verify"].(Obj); !ok {
		t.Fatalf("当前库新增字段应保留：%v", got)
	}
}

func TestMergeTrackSaveKeepsTaskDeletion(t *testing.T) {
	base := Obj{"id": "a", "issues": []interface{}{"x"}}
	next := Obj{"id": "a"}
	cur := Obj{"id": "a", "issues": []interface{}{"y"}}
	got := mergeTrackSave(base, next, cur)
	if _, ok := got["issues"]; ok {
		t.Fatalf("任务删除的字段不应被当前库复活：%v", got)
	}
}
