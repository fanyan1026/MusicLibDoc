package library

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func mergeTrackPtr(o map[string]any) *model.Track {
	t := codec.TrackFromObj(o)
	return &t
}

func TestMergeTrackSaveKeepsCurrentManualWhenTaskDidNotTouchIt(t *testing.T) {
	base := map[string]any{"id": "a", "manual": map[string]any{"done": false}, "album": "旧专辑", "lrc_path": "/old.lrc"}
	next := map[string]any{"id": "a", "manual": map[string]any{"done": false}, "album": "旧专辑", "lrc_path": "/new.lrc"}
	cur := map[string]any{"id": "a", "manual": map[string]any{"done": true, "by": "user"}, "album": "用户改过的专辑", "lrc_path": "/old.lrc"}

	got := codec.Obj(MergeTrackSave(mergeTrackPtr(base), codec.TrackFromObj(next), mergeTrackPtr(cur)))
	if got["lrc_path"] != "/new.lrc" {
		t.Fatalf("任务修改的歌词路径应生效：%v", got)
	}
	manual, _ := got["manual"].(map[string]any)
	if manual["done"] != true {
		t.Fatalf("任务未改动 manual，应保留运行期间用户标记：%v", got)
	}
	if got["album"] != "用户改过的专辑" {
		t.Fatalf("任务未改动 album，应保留用户新改的专辑：%v", got)
	}
}

func TestMergeTrackSaveUsesTaskValueWhenTaskChangedIt(t *testing.T) {
	base := map[string]any{"id": "a", "perfect": false}
	next := map[string]any{"id": "a", "perfect": true}
	cur := map[string]any{"id": "a", "perfect": false, "verify": map[string]any{"status": "ok"}}
	got := codec.Obj(MergeTrackSave(mergeTrackPtr(base), codec.TrackFromObj(next), mergeTrackPtr(cur)))
	if got["perfect"] != true {
		t.Fatalf("任务主动改动的字段应采用任务值：%v", got)
	}
	if _, ok := got["verify"].(map[string]any); !ok {
		t.Fatalf("当前库新增字段应保留：%v", got)
	}
}

func TestMergeTrackSaveKeepsTaskDeletion(t *testing.T) {
	base := map[string]any{"id": "a", "issues": []interface{}{"x"}}
	next := map[string]any{"id": "a"}
	cur := map[string]any{"id": "a", "issues": []interface{}{"y"}}
	got := codec.Obj(MergeTrackSave(mergeTrackPtr(base), codec.TrackFromObj(next), mergeTrackPtr(cur)))
	if _, ok := got["issues"]; ok {
		t.Fatalf("任务删除的字段不应被当前库复活：%v", got)
	}
}

func TestApplyTrackEntriesRenameChainUsesOwnPreviousRecord(t *testing.T) {
	baseA := map[string]any{"id": "a", "path": "/a.mp3", "artist": "A", "manual": map[string]any{"by": "A"}}
	baseB := map[string]any{"id": "b", "path": "/b.mp3", "artist": "B", "manual": map[string]any{"by": "B"}}
	tracks := map[string]model.Track{
		"a": codec.TrackFromObj(core.CopyObj(baseA)),
		"b": codec.TrackFromObj(core.CopyObj(baseB)),
	}
	recB := core.CopyObj(baseB)
	recB["id"], recB["prev_id"], recB["path"] = "c", "b", "/c.mp3"
	recA := core.CopyObj(baseA)
	recA["id"], recA["prev_id"], recA["path"] = "b", "a", "/b.mp3"

	// B 先 b→c 腾出 b，随后 A 才能 a→b；合并时 b 上仍是 B 的旧记录。
	applyPlannedTrackEntries(tracks, []saveEntry{
		{Rec: codec.TrackFromObj(recB), Base: mergeTrackPtr(baseB)},
		{Rec: codec.TrackFromObj(recA), Base: mergeTrackPtr(baseA)},
	})
	if len(tracks) != 2 {
		t.Fatalf("改名链最终 ID 错误：%v", tracks)
	}
	if _, ok := tracks["a"]; ok {
		t.Fatalf("改名链最终 ID 错误：旧键 a 仍存在")
	}
	gotA := codec.Obj(tracks["b"])
	gotB := codec.Obj(tracks["c"])
	if gotA["artist"] != "A" || gotA["manual"].(map[string]any)["by"] != "A" {
		t.Fatalf("A 改名后混入目标 ID 上 B 的旧字段：%v", gotA)
	}
	if gotB["artist"] != "B" || gotB["manual"].(map[string]any)["by"] != "B" {
		t.Fatalf("B 改名后字段错误：%v", gotB)
	}
	if _, ok := gotA["prev_id"]; ok {
		t.Fatal("落库记录不得保留 prev_id")
	}
}
