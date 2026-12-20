package jobs

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestJobSettersAndAbort(t *testing.T) {
	j := newTestJob()
	j.SetStatus("running")
	j.SetStage("fix", "开始")
	j.Tick(50, "一半")
	j.SetTotal(10)
	j.SetSummary(core.Obj{"total": 10})
	j.setQPos(3)
	if j.GetStatus() != "running" || j.Stage != "fix" || j.Progress != 50 || j.Total != 10 || j.QPos != 3 {
		t.Fatalf("任务字段未写入: %+v", j.Snapshot())
	}
	if j.IdleFor() < 0 {
		t.Fatal("IdleFor 不应为负")
	}
	j.abort("boom")
	if j.GetStatus() != "error" || !j.Cancelled() || j.abortMsg != "boom" {
		t.Fatalf("abort 状态=%s cancel=%v msg=%s", j.GetStatus(), j.Cancelled(), j.abortMsg)
	}
	// 已进入终态后再 abort 不应覆盖原消息。
	j.abort("again")
	if j.abortMsg != "boom" {
		t.Fatalf("终态被重复覆盖: %s", j.abortMsg)
	}
}

func TestMergeTrackSaveKeepsFtFields(t *testing.T) {
	base := core.Obj{"id": "t1", "title": "晴天"}
	next := core.Obj{"id": "t1", "title": "晴天 (Live)"}
	cur := core.Obj{"id": "t1", "title": "晴天", "manual": core.Obj{"perfect": true}, "translated": true}
	out := MergeTrackSave(base, next, cur)
	if out["title"] != "晴天 (Live)" {
		t.Fatalf("任务修改的 title 应采用 next: %v", out)
	}
	if out["translated"] != true {
		t.Fatalf("任务未改的新增字段应保留: %v", out)
	}
	manual, ok := out["manual"].(core.Obj)
	if !ok || manual["perfect"] != true {
		t.Fatalf("任务未改的 manual 应保留: %v", out["manual"])
	}
}

func TestMergeTrackSaveNilAndDeepEqual(t *testing.T) {
	next := core.Obj{"id": "t1", "title": "晴天"}
	if got := MergeTrackSave(nil, next, core.Obj{"id": "t1"}); len(got) != 2 || got["title"] != "晴天" {
		t.Fatalf("base 为 nil 应直接返回 next: %v", got)
	}
	base := core.Obj{"id": "t1", "title": "晴天"}
	cur := core.Obj{"id": "t1", "title": "晴天"}
	if got := MergeTrackSave(base, next, cur); got["title"] != "晴天" {
		t.Fatalf("base==cur 应直接采用 next: %v", got)
	}
}

func TestApplyTrackEntriesRename(t *testing.T) {
	tracks := core.Obj{
		"old": core.Obj{"id": "old", "title": "晴天", "path": "a.flac"},
	}
	applyPlannedTrackEntries(tracks, []TrackSaveEntry{{
		Rec:  core.Obj{"id": "new", "prev_id": "old", "title": "晴天 (Live)", "path": "a.flac"},
		Base: core.Obj{"id": "old", "title": "晴天", "path": "a.flac"},
	}})
	if _, ok := tracks["old"]; ok {
		t.Fatal("旧 id 应被删除")
	}
	rec, ok := tracks["new"].(core.Obj)
	if !ok {
		t.Fatalf("新记录未写入: %v", tracks)
	}
	if rec["prev_id"] != nil {
		t.Fatalf("prev_id 应被清理: %v", rec)
	}
	if rec["path"] != "a.flac" || rec["title"] != "晴天 (Live)" {
		t.Fatalf("字段合并不正确: %v", rec)
	}
}
