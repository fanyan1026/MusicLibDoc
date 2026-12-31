package codec_test

import (
	"encoding/json"
	. "github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"reflect"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model/state"
)

func TestTrackJSONContract(t *testing.T) {
	tr := Track{
		ID: "t1", Path: "/music/a.flac", Title: "晴天", Artist: "周杰伦",
		Duration: 269.5, Scan: state.Scan{Issues: []Issue{{Code: "lrc_missing", Level: "warn"}}},
	}
	b, err := codec.MarshalTrack(tr)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"id":"t1","path":"/music/a.flac","title":"晴天","artist":"周杰伦","duration":269.5,"issues":[{"code":"lrc_missing","level":"warn"}]}`
	if string(b) != want {
		t.Fatalf("Track JSON=%s，期望 %s", b, want)
	}
}

// Issue.Extra 不能因为字段顺序快路径而丢失，必须与 codec.Obj 输出一致。
func TestTrackJSONPreservesIssueExtra(t *testing.T) {
	tr := Track{
		ID: "t1",
		Scan: state.Scan{Issues: []Issue{{
			Code: "lrc_missing", Level: "warn", Extra: map[string]any{"custom": "v"},
		}}},
	}
	b, err := codec.MarshalTrack(tr)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	issues, ok := m["issues"].([]any)
	if !ok || len(issues) != 1 {
		t.Fatalf("issues 输出不对：%s", b)
	}
	is, _ := issues[0].(map[string]any)
	if is["custom"] != "v" {
		t.Fatalf("Issue.Extra 在 JSON 中丢失：%s", b)
	}
	objIssues, _ := codec.Obj(tr)["issues"].([]any)
	objIssue, _ := objIssues[0].(map[string]any)
	if !reflect.DeepEqual(is, objIssue) {
		t.Fatalf("MarshalTrack 与 Obj 输出不一致：json=%#v obj=%#v", is, objIssue)
	}
}

// 非 nil 空切片在旧 JSON 协议里要输出 []，不能被字段顺序快路径的 omitempty 吞掉。
func TestTrackJSONPreservesExplicitEmptySlices(t *testing.T) {
	tr := Track{ID: "t1", Scan: state.Scan{Issues: []Issue{}, FixedActions: []any{}}, Display: state.Display{ArtistFeat: []string{}}}
	b, err := codec.MarshalTrack(tr)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"issues", "fixed_actions", "artist_feat"} {
		v, ok := m[k].([]any)
		if !ok || len(v) != 0 {
			t.Fatalf("%s 应输出空数组，实际 %s", k, b)
		}
	}
}

func TestTrackObjRoundTripKeepsUnknownFields(t *testing.T) {
	o := map[string]any{
		"id": "t1", "path": "/music/a.flac", "title": "晴天", "duration": 269.5,
		"custom_flag": true, "album": "叶惠美",
		"issues": []interface{}{map[string]any{"code": "x", "level": "warn", "custom": "v"}},
	}
	tr := codec.TrackFromObj(o)
	if tr.ID != "t1" || tr.Title != "晴天" || tr.Duration != 269.5 || len(tr.Issues) != 1 {
		t.Fatalf("TrackFromObj=%#v", tr)
	}
	if tr.Extra["custom_flag"] != true {
		t.Fatalf("未知字段没进 Extra：%#v", tr.Extra)
	}
	back := codec.Obj(tr)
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
	is, _ := issues[0].(map[string]any)
	if is["custom"] != "v" {
		t.Fatalf("Issue 未知字段丢失：%#v", is)
	}
}

// Obj(true) 必须与 Obj() 输出完全一致；区别只是浅层复用 raw 的嵌套值。
func TestTrackReadOnlyObjMatchesObj(t *testing.T) {
	tr := codec.TrackFromObj(map[string]any{
		"id": "t1", "path": "/music/a.flac", "title": "晴天", "artist": "周杰伦",
		"duration": 269.5, "album": "叶惠美", "custom_flag": true,
		"cover_embedded_path": "/music/a/cover.jpg",
		"issues":              []interface{}{map[string]any{"code": "x", "level": "warn", "custom": "v"}},
		"verify":              map[string]any{"matched": true},
	})
	got, want := codec.Obj(tr, true), codec.Obj(tr)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Obj(true) 与 Obj() 不一致：\ngot=%#v\nwant=%#v", got, want)
	}
	// 顶层 map 必须独立，builder 里 delete/覆盖键不影响其他调用。
	got["title"] = "改过"
	if codec.Obj(tr)["title"] != "晴天" {
		t.Fatal("Obj(true) 顶层 map 与源对象共享")
	}
	exact := codec.TrackFromObj(map[string]any{
		"id": "t2", "title": "七里香", "duration": 299,
		"custom": map[string]any{"k": "v"},
		"issues": []interface{}{map[string]any{"code": "x", "level": "warn"}},
	})
	if got, want := codec.Obj(exact, true), codec.Obj(exact); !reflect.DeepEqual(got, want) {
		t.Fatalf("ObjExact(true) 与 ObjExact() 不一致：\ngot=%#v\nwant=%#v", got, want)
	}
}

func TestIssueNoteParamsPreservesTypedAndExtra(t *testing.T) {
	is := Issue{Code: "lrc_missing", Level: "warn", Detail: "缺歌词", Fix: "lyric", Extra: map[string]any{"custom": "v"}}
	got := is.NoteParams()
	if got["code"] != "lrc_missing" || got["level"] != "warn" || got["detail"] != "缺歌词" ||
		got["fix"] != "lyric" || got["custom"] != "v" {
		t.Fatalf("Issue.NoteParams 丢字段：%#v", got)
	}
}

func TestIssueJSON(t *testing.T) {
	b, _ := json.Marshal(Issue{Code: "x", Detail: "d", Level: "error"})
	if string(b) != `{"code":"x","level":"error","detail":"d"}` {
		t.Fatalf("Issue JSON=%s", b)
	}
}

func TestTracksToObjRoundTrip(t *testing.T) {
	src := []map[string]any{{"id": "t1", "title": "晴天", "custom": "keep"}}
	tracks := codec.TracksFromObj(src)
	back := codec.TracksToObj(tracks)
	if len(back) != 1 || core.Str(back[0]["id"]) != "t1" || core.Str(back[0]["custom"]) != "keep" {
		t.Fatalf("批量转换丢字段：%v", back)
	}
	back[0]["title"] = "改过"
	if tracks[0].Title != "晴天" {
		t.Fatalf("TracksToObj 不应回写 Track：%q", tracks[0].Title)
	}
}

func TestTrackFromObjAcceptsObjIssueSlice(t *testing.T) {
	tr := codec.TrackFromObj(map[string]any{"id": "t1", "issues": []map[string]any{{"code": "x", "level": "warn"}}})
	if len(tr.Issues) != 1 || tr.Issues[0].Code != "x" {
		t.Fatalf("[]Obj issues 未转换：%#v", tr.Issues)
	}
	if got := codec.Obj(tr); len(core.AsList(got["issues"])) != 1 {
		t.Fatalf("ObjExact 丢了 issues：%v", got)
	}
}

func TestTrackObjClearsTypedFields(t *testing.T) {
	tr := codec.TrackFromObj(map[string]any{"id": "t1", "title": "旧", "manual": true})
	tr.Title = ""
	tr.Manual = false
	for name, out := range map[string]map[string]any{"Obj": codec.Obj(tr), "ObjExact": codec.Obj(tr)} {
		if _, ok := out["title"]; ok {
			t.Fatalf("%s 应删除清空的 title", name)
		}
		if _, ok := out["manual"]; ok {
			t.Fatalf("%s 应删除清空的 manual", name)
		}
	}
}

func TestTrackPreservesLegacyManualFlags(t *testing.T) {
	tr := codec.TrackFromObj(map[string]any{"id": "t1", "manual": map[string]any{"perfect": true, "instrumental": true}})
	got := codec.Obj(tr)
	flags, ok := got["manual"].(map[string]any)
	if !ok || flags["perfect"] != true || flags["instrumental"] != true {
		t.Fatalf("旧库 manual 标记丢失：%v", got)
	}
}
