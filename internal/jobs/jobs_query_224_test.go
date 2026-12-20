package jobs

import (
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"path/filepath"
	"testing"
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
	tracks := core.Obj{"a": core.CopyObj(baseA), "b": core.CopyObj(baseB)}
	recB := core.CopyObj(baseB)
	recB["id"], recB["prev_id"], recB["path"] = "c", "b", "/c.mp3"
	recA := core.CopyObj(baseA)
	recA["id"], recA["prev_id"], recA["path"] = "b", "a", "/b.mp3"

	// B 先 b→c 腾出 b，随后 A 才能 a→b；合并时 b 上仍是 B 的旧记录。
	applyPlannedTrackEntries(tracks, []TrackSaveEntry{{Rec: recB, Base: baseB}, {Rec: recA, Base: baseA}})
	if len(tracks) != 2 || tracks["a"] != nil {
		t.Fatalf("改名链最终 ID 错误：%v", tracks)
	}
	gotA, _ := tracks["b"].(core.Obj)
	gotB, _ := tracks["c"].(core.Obj)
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

func TestRenamedScopeIDsUsesPendingRenameBeforeCallerClearsPrevID(t *testing.T) {
	ids := []string{"old", "other"}
	recs := []core.Obj{{"id": "new", "prev_id": "old"}, {"id": "other"}}
	got := RenamedScopeIDs(ids, recs)
	if got[0] != "new" || got[1] != "other" || ids[0] != "old" {
		t.Fatalf("全自动范围 ID 未正确随改名更新：got=%v original=%v", got, ids)
	}
}

func TestRecheckTrackPreservesAutoScrapeBaseline(t *testing.T) {
	rec := core.Obj{
		"id": "a", "path": filepath.Join(t.TempDir(), "missing.mp3"),
		"auto_sig": "sig", "auto_at": int64(123), "auto_try": float64(2), "auto_try_sig": "try-sig",
	}
	got := RecheckTrack(rec, "", core.Obj{})
	for _, k := range []string{"auto_sig", "auto_at", "auto_try", "auto_try_sig"} {
		if got[k] != rec[k] {
			t.Errorf("复检丢失自动刮削字段 %s：got=%v want=%v", k, got[k], rec[k])
		}
	}
}
