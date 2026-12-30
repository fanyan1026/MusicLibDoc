package codec_test

import (
	"encoding/json"
	. "github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/model/state"
	"reflect"
	"testing"
)

func sampleLibraryObj() map[string]any {
	return map[string]any{
		"tracks": map[string]any{
			"t1": map[string]any{"id": "t1", "path": "/music/a.flac", "title": "晴天", "duration": 269.5, "custom_flag": true},
			"t2": map[string]any{"id": "t2", "path": "/music/b.flac", "status": "ok"},
		},
		"albums": map[string]any{
			"a1": map[string]any{
				"name": "叶惠美", "artist": "周杰伦", "year": float64(2003), "id": "18905",
				"source": "网易云", "manual": true, "tag_locked": true, "tag_lock_reason": "用户锁定",
				"ts": float64(1700000000), "songs": []interface{}{"t1", "t2"}, "state": "matched",
			},
		},
		"album_meta": map[string]any{
			"a2": map[string]any{"name": "旧专辑", "id": "77"},
		},
		"stats":      map[string]any{"total": float64(2), "ok": float64(1)},
		"orphans":    []interface{}{"/music/orphan.lrc"},
		"updated":    float64(1700000100),
		"rev":        float64(1700000100000),
		"custom_top": "keep-me",
	}
}

func jsonOf(t *testing.T, v interface{}) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(b)
}

func TestLibraryFromObjTypedFields(t *testing.T) {
	lib := codec.LibraryFromObj(sampleLibraryObj())
	if len(lib.Tracks) != 2 {
		t.Fatalf("tracks=%d", len(lib.Tracks))
	}
	if tr := lib.Tracks["t1"]; tr.ID != "t1" || tr.Title != "晴天" || tr.Duration != 269.5 || tr.Extra["custom_flag"] != true {
		t.Fatalf("track 字段不对：%#v", tr)
	}
	al := lib.Albums["a1"]
	if al.Name != "叶惠美" || al.Artist != "周杰伦" || al.Year != 2003 || al.PlatformID != "18905" ||
		al.Source != "网易云" || !al.Manual || !al.TagLocked || al.TagLockReason != "用户锁定" || al.UpdatedAt != 1700000000 {
		t.Fatalf("album 字段不对：%#v", al)
	}
	if _, ok := al.Extra["songs"]; !ok {
		t.Fatalf("album 未知字段没进 Extra：%#v", al.Extra)
	}
	if legacy := lib.AlbumMeta["a2"]; legacy.Name != "旧专辑" || legacy.PlatformID != "77" {
		t.Fatalf("album_meta 未解析：%#v", legacy)
	}
	if lib.Stats["total"] != float64(2) {
		t.Fatalf("stats=%v", lib.Stats)
	}
	if !reflect.DeepEqual(lib.Orphans, []string{"/music/orphan.lrc"}) {
		t.Fatalf("orphans=%v", lib.Orphans)
	}
	if lib.Updated != 1700000100 || lib.Rev != 1700000100000 {
		t.Fatalf("updated=%d rev=%d", lib.Updated, lib.Rev)
	}
	if lib.Extra["custom_top"] != "keep-me" {
		t.Fatalf("未知顶层键丢失：%#v", lib.Extra)
	}
}

func TestLibraryObjRoundTripJSONEqual(t *testing.T) {
	src := sampleLibraryObj()
	want := jsonOf(t, src)
	got := codec.Obj(codec.LibraryFromObj(src))
	if g := jsonOf(t, got); g != want {
		t.Fatalf("整库往返后 JSON 变了：\n got=%s\nwant=%s", g, want)
	}
}

func TestLibraryObjDoesNotAliasSource(t *testing.T) {
	src := sampleLibraryObj()
	lib := codec.LibraryFromObj(src)
	lib.Tracks["t1"] = func() Track {
		tr := lib.Tracks["t1"]
		tr.Title = "改过"
		return tr
	}()
	lib.Albums["a1"] = func() Album {
		al := lib.Albums["a1"]
		al.Name = "改过"
		return al
	}()
	if src["tracks"].(map[string]any)["t1"].(map[string]any)["title"] != "晴天" {
		t.Fatal("修改快照不应回写原始 tracks map")
	}
	if src["albums"].(map[string]any)["a1"].(map[string]any)["name"] != "叶惠美" {
		t.Fatal("修改快照不应回写原始 albums map")
	}
}

func TestLibraryFromObjAcceptsStringOrphansAndMissingMaps(t *testing.T) {
	lib := codec.LibraryFromObj(map[string]any{"tracks": map[string]any{}, "orphans": []string{"/a.lrc", "/b.lrc"}})
	if !reflect.DeepEqual(lib.Orphans, []string{"/a.lrc", "/b.lrc"}) {
		t.Fatalf("[]string orphans 未解析：%v", lib.Orphans)
	}
	if lib.Albums != nil || lib.AlbumMeta != nil {
		t.Fatal("缺失 albums 时应保持 nil，Obj() 不应凭空补键")
	}
	out := codec.Obj(lib)
	if _, has := out["albums"]; has {
		t.Fatalf("Obj() 不应补建 albums：%v", out)
	}
	if _, has := out["album_meta"]; has {
		t.Fatalf("Obj() 不应补建 album_meta：%v", out)
	}
	if _, has := out["tracks"]; !has {
		t.Fatalf("Obj() 必须带 tracks：%v", out)
	}
}

func TestLibraryCloneDetachesTrackContainers(t *testing.T) {
	lib := &Library{Tracks: map[string]Track{
		"t1": {
			ID: "t1", Review: state.Review{Verify: &TrackVerify{Status: "ok", Extra: map[string]any{"matched": true}}}, Scan: state.Scan{Issues: []Issue{{Code: "lrc_wrong", Extra: map[string]any{"nested": "原值"}}}}, Extra: map[string]any{"nested": "原值"},
		},
	}}

	cp := lib.Clone()
	ct := cp.Tracks["t1"]
	ct.Verify.Extra["matched"] = false
	ct.Issues[0].Extra["nested"] = "新值"
	ct.Extra["nested"] = "新值"

	if lib.Tracks["t1"].Verify.Extra["matched"] != true {
		t.Fatal("Verify 未深拷贝")
	}
	if lib.Tracks["t1"].Issues[0].Extra["nested"] != "原值" {
		t.Fatal("Issue.Extra 未深拷贝")
	}
	if lib.Tracks["t1"].Extra["nested"] != "原值" {
		t.Fatal("Extra 未深拷贝")
	}
}

func TestLibraryTrackKeysSorted(t *testing.T) {
	lib := codec.LibraryFromObj(map[string]any{"tracks": map[string]any{
		"b": map[string]any{"id": "b"}, "a": map[string]any{"id": "a"}, "c": map[string]any{"id": "c"},
	}})
	if got := lib.TrackKeys(); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("TrackKeys=%v", got)
	}
	var nilLib *Library
	if codec.Obj(nilLib) != nil || nilLib.TrackKeys() != nil {
		t.Fatal("nil Library 应安全返回 nil")
	}
}

func TestAlbumYearStringNormalizedOrPreserved(t *testing.T) {
	a := codec.AlbumFromObj(map[string]any{"name": "老专辑", "year": "2005"})
	if a.Year != 2005 || codec.Obj(a)["year"] != 2005 {
		t.Fatalf("数字字符串年份应归一成 int：year=%d obj=%v", a.Year, codec.Obj(a))
	}
	b := codec.AlbumFromObj(map[string]any{"name": "未知年份", "year": "未知"})
	if b.Year != 0 {
		t.Fatalf("非数字年份不应转成数字：%d", b.Year)
	}
	if got := codec.Obj(b)["year"]; got != "未知" {
		t.Fatalf("非数字历史年份应原样保留，得到 %#v", got)
	}
}
