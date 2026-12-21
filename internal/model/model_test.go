package model

import (
	"encoding/json"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestTrackJSONContract(t *testing.T) {
	tr := Track{
		ID: "t1", Path: "/music/a.flac", Title: "晴天", Artist: "周杰伦",
		Duration: 269.5,
		Issues:   []Issue{{Code: "lrc_missing", Level: "warn"}},
	}
	b, err := json.Marshal(tr)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"id":"t1","path":"/music/a.flac","title":"晴天","artist":"周杰伦","duration":269.5,"issues":[{"code":"lrc_missing","level":"warn"}]}`
	if string(b) != want {
		t.Fatalf("Track JSON=%s，期望 %s", b, want)
	}
}

func TestTrackObjRoundTripKeepsUnknownFields(t *testing.T) {
	o := core.Obj{
		"id": "t1", "path": "/music/a.flac", "title": "晴天", "duration": 269.5,
		"custom_flag": true, "album": "叶惠美",
		"issues": []interface{}{core.Obj{"code": "x", "level": "warn", "custom": "v"}},
	}
	tr := TrackFromObj(o)
	if tr.ID != "t1" || tr.Title != "晴天" || tr.Duration != 269.5 || len(tr.Issues) != 1 {
		t.Fatalf("TrackFromObj=%#v", tr)
	}
	if tr.Extra["custom_flag"] != true {
		t.Fatalf("未知字段没进 Extra：%#v", tr.Extra)
	}
	back := tr.Obj()
	if back["id"] != "t1" || back["title"] != "晴天" || back["custom_flag"] != true || back["album"] != "叶惠美" {
		t.Fatalf("Track.Obj 丢字段：%#v", back)
	}
	if _, ok := back["duration"].(float64); !ok {
		t.Fatalf("duration 类型不对：%T", back["duration"])
	}
	issues, ok := back["issues"].([]interface{})
	if !ok || len(issues) != 1 {
		t.Fatalf("issues 回写不对：%#v", back["issues"])
	}
	is, _ := issues[0].(core.Obj)
	if is["custom"] != "v" {
		t.Fatalf("Issue 未知字段丢失：%#v", is)
	}
}

func TestIssueAndSnapshotJSON(t *testing.T) {
	b, _ := json.Marshal(Issue{Code: "x", Detail: "d", Level: "error"})
	if string(b) != `{"code":"x","level":"error","detail":"d"}` {
		t.Fatalf("Issue JSON=%s", b)
	}
	snap := JobSnapshot{ID: "j1", Title: "扫描", Status: "done", Progress: 1, Total: 2}
	b, _ = json.Marshal(snap)
	if string(b) != `{"id":"j1","title":"扫描","status":"done","progress":1,"total":2}` {
		t.Fatalf("JobSnapshot JSON=%s", b)
	}
}

func TestTracksToObjRoundTrip(t *testing.T) {
	src := []core.Obj{{"id": "t1", "title": "晴天", "custom": "keep"}}
	tracks := TracksFromObj(src)
	back := TracksToObj(tracks)
	if len(back) != 1 || core.Str(back[0]["id"]) != "t1" || core.Str(back[0]["custom"]) != "keep" {
		t.Fatalf("批量转换丢字段：%v", back)
	}
	back[0]["title"] = "改过"
	if tracks[0].Title != "晴天" {
		t.Fatalf("TracksToObj 不应回写 Track：%q", tracks[0].Title)
	}
}

func TestTrackFromObjAcceptsObjIssueSlice(t *testing.T) {
	tr := TrackFromObj(core.Obj{"id": "t1", "issues": []core.Obj{{"code": "x", "level": "warn"}}})
	if len(tr.Issues) != 1 || tr.Issues[0].Code != "x" {
		t.Fatalf("[]Obj issues 未转换：%#v", tr.Issues)
	}
	if got := tr.ObjExact(); len(core.AsList(got["issues"])) != 1 {
		t.Fatalf("ObjExact 丢了 issues：%v", got)
	}
}

func TestTrackObjExactClearsTypedFieldsOnly(t *testing.T) {
	tr := TrackFromObj(core.Obj{"id": "t1", "title": "旧", "manual": true})
	tr.Title = ""
	tr.Manual = false
	if _, ok := tr.ObjExact()["title"]; ok {
		t.Fatal("ObjExact 应删除清空的 title")
	}
	if _, ok := tr.ObjExact()["manual"]; ok {
		t.Fatal("ObjExact 应删除清空的 manual")
	}
	if _, ok := tr.Obj()["title"]; !ok {
		t.Fatal("Obj 仍应保留 raw 旧值以兼容旧调用方")
	}
}

func TestTrackPreservesLegacyManualFlags(t *testing.T) {
	tr := TrackFromObj(core.Obj{"id": "t1", "manual": core.Obj{"perfect": true, "instrumental": true}})
	got := tr.ObjExact()
	flags, ok := got["manual"].(core.Obj)
	if !ok || flags["perfect"] != true || flags["instrumental"] != true {
		t.Fatalf("旧库 manual 标记丢失：%v", got)
	}
}
