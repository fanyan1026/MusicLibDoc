package library

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestMergeTrackSaveKeepsCurrentManualWhenTaskDidNotTouchIt(t *testing.T) {
	base := core.Obj{"id": "a", "manual": core.Obj{"done": false}, "album": "旧专辑", "lrc_path": "/old.lrc"}
	next := core.Obj{"id": "a", "manual": core.Obj{"done": false}, "album": "旧专辑", "lrc_path": "/new.lrc"}
	cur := core.Obj{"id": "a", "manual": core.Obj{"done": true, "by": "user"}, "album": "用户改过的专辑", "lrc_path": "/old.lrc"}

	got := MergeTrackSave(base, next, cur)
	if got["lrc_path"] != "/new.lrc" {
		t.Fatalf("任务修改的歌词路径应生效：%v", got)
	}
	manual, _ := got["manual"].(core.Obj)
	if manual["done"] != true {
		t.Fatalf("任务未改动 manual，应保留运行期间用户标记：%v", got)
	}
	if got["album"] != "用户改过的专辑" {
		t.Fatalf("任务未改动 album，应保留用户新改的专辑：%v", got)
	}
}

func TestMergeTrackSaveUsesTaskValueWhenTaskChangedIt(t *testing.T) {
	base := core.Obj{"id": "a", "perfect": false}
	next := core.Obj{"id": "a", "perfect": true}
	cur := core.Obj{"id": "a", "perfect": false, "verify": core.Obj{"status": "ok"}}
	got := MergeTrackSave(base, next, cur)
	if got["perfect"] != true {
		t.Fatalf("任务主动改动的字段应采用任务值：%v", got)
	}
	if _, ok := got["verify"].(core.Obj); !ok {
		t.Fatalf("当前库新增字段应保留：%v", got)
	}
}

func TestMergeTrackSaveKeepsTaskDeletion(t *testing.T) {
	base := core.Obj{"id": "a", "issues": []interface{}{"x"}}
	next := core.Obj{"id": "a"}
	cur := core.Obj{"id": "a", "issues": []interface{}{"y"}}
	got := MergeTrackSave(base, next, cur)
	if _, ok := got["issues"]; ok {
		t.Fatalf("任务删除的字段不应被当前库复活：%v", got)
	}
}

func TestApplyTrackEntriesRenameChainUsesOwnPreviousRecord(t *testing.T) {
	baseA := core.Obj{"id": "a", "path": "/a.mp3", "artist": "A", "manual": core.Obj{"by": "A"}}
	baseB := core.Obj{"id": "b", "path": "/b.mp3", "artist": "B", "manual": core.Obj{"by": "B"}}
	tracks := map[string]model.Track{
		"a": model.TrackFromObj(core.CopyObj(baseA)),
		"b": model.TrackFromObj(core.CopyObj(baseB)),
	}
	recB := core.CopyObj(baseB)
	recB["id"], recB["prev_id"], recB["path"] = "c", "b", "/c.mp3"
	recA := core.CopyObj(baseA)
	recA["id"], recA["prev_id"], recA["path"] = "b", "a", "/b.mp3"

	// B 先 b→c 腾出 b，随后 A 才能 a→b；合并时 b 上仍是 B 的旧记录。
	applyPlannedTrackEntries(tracks, []saveEntry{{Rec: recB, Base: baseB}, {Rec: recA, Base: baseA}})
	if len(tracks) != 2 {
		t.Fatalf("改名链最终 ID 错误：%v", tracks)
	}
	if _, ok := tracks["a"]; ok {
		t.Fatalf("改名链最终 ID 错误：旧键 a 仍存在")
	}
	gotA := tracks["b"].Obj()
	gotB := tracks["c"].Obj()
	if gotA["artist"] != "A" || gotA["manual"].(core.Obj)["by"] != "A" {
		t.Fatalf("A 改名后混入目标 ID 上 B 的旧字段：%v", gotA)
	}
	if gotB["artist"] != "B" || gotB["manual"].(core.Obj)["by"] != "B" {
		t.Fatalf("B 改名后字段错误：%v", gotB)
	}
	if _, ok := gotA["prev_id"]; ok {
		t.Fatal("落库记录不得保留 prev_id")
	}
}
