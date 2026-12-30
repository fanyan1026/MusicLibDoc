package codec_test

import (
	"encoding/json"
	. "github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestTrackDiscAndYearRoundTrip(t *testing.T) {
	tr := codec.TrackFromObj(map[string]any{"id": "t1", "disc": "2", "year": float64(2004)})
	if tr.Disc != "2" {
		t.Fatalf("disc 应进入 typed 字段：%q", tr.Disc)
	}
	if y, ok := tr.Year.(float64); !ok || y != 2004 {
		t.Fatalf("year 应保留数值类型：%#v", tr.Year)
	}
	obj := codec.Obj(tr)
	if core.Str(obj["disc"]) != "2" {
		t.Fatalf("Obj() 应输出 disc：%#v", obj)
	}
	if _, has := obj["disc_no"]; has {
		t.Fatalf("不应再输出旧别名 disc_no：%#v", obj)
	}
	if y, ok := obj["year"].(float64); !ok || y != 2004 {
		t.Fatalf("Obj() 改写 year 类型：%#v", obj["year"])
	}

	// 兼容早期 typed 误写的 disc_no，并统一迁回 disc。
	legacy := codec.TrackFromObj(map[string]any{"id": "t2", "disc_no": "3"})
	if legacy.Disc != "3" {
		t.Fatalf("disc_no 兼容读取失败：%q", legacy.Disc)
	}
	legacyObj := codec.Obj(legacy)
	if core.Str(legacyObj["disc"]) != "3" {
		t.Fatalf("disc_no 未迁回 disc：%#v", legacyObj)
	}
	if _, has := legacyObj["disc_no"]; has {
		t.Fatalf("旧别名应清理：%#v", legacyObj)
	}
	legacy.Disc = ""
	if _, has := codec.Obj(legacy)["disc"]; has {
		t.Fatalf("清空 Disc 后 ObjExact 不应保留旧值：%#v", codec.Obj(legacy))
	}
}

func TestAlbumObjExactClearsTypedFields(t *testing.T) {
	a := codec.AlbumFromObj(map[string]any{
		"name": "旧专辑", "artist": "旧歌手", "year": float64(2003),
		"manual": true, "tag_locked": true, "ts": float64(1700000000),
	})
	a.Name, a.Artist, a.Year = "", "", 0
	a.Manual, a.TagLocked, a.UpdatedAt = false, false, 0
	exact := codec.Obj(a)
	for _, k := range []string{"name", "artist", "year", "manual", "tag_locked", "ts"} {
		if _, has := exact[k]; has {
			t.Fatalf("ObjExact 应删除被清空的字段 %s：%#v", k, exact)
		}
	}
}

func TestAlbumHelpersDetachAndDetectEmpty(t *testing.T) {
	var zero Album
	if !zero.IsEmpty() {
		t.Fatal("零值 Album 应为空")
	}
	a := Album{}
	a.SetExtra("songs", []any{map[string]any{"title": "晴天"}})
	if a.IsEmpty() {
		t.Fatal("只含 Extra 字段的 Album 不应判空")
	}
	cp := a.Clone()
	cp.Extra["songs"].([]any)[0].(map[string]any)["title"] = "改过"
	if a.Extra["songs"].([]any)[0].(map[string]any)["title"] != "晴天" {
		t.Fatal("Clone 未深拷贝 Extra")
	}
	if (Album{Name: "专辑"}).IsEmpty() {
		t.Fatal("带名称的 Album 不应判空")
	}
}

func TestJobEventJSONContract(t *testing.T) {
	ev := JobEvent{
		Kind: "failed", Code: "lyrics_failed", Message: "失败",
		TrackID: "t1", Name: "曲目", Action: "replace",
		Params: NoteParams{"detail": "磁盘已满"}, Seq: 2, T: "12:00:00",
	}
	b, _ := json.Marshal(ev)
	want := `{"kind":"failed","code":"lyrics_failed","message":"失败","track_id":"t1","name":"曲目","action":"replace","params":{"detail":"磁盘已满"},"seq":2,"t":"12:00:00"}`
	if string(b) != want {
		t.Fatalf("JobEvent JSON=%s，期望 %s", b, want)
	}
	empty, _ := json.Marshal(JobEvent{Kind: "stage", Seq: 1, T: "12:00:00"})
	if string(empty) != `{"kind":"stage","seq":1,"t":"12:00:00"}` {
		t.Fatalf("空可选字段应省略：%s", empty)
	}
}
