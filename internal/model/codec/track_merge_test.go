package codec_test

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func trackFromObj(o map[string]any) model.Track {
	return codec.TrackFromObj(o)
}

func ptr(t model.Track) *model.Track { return &t }

func TestMergeTrackNilBaseOrCurUsesNextClone(t *testing.T) {
	next := trackFromObj(map[string]any{"id": "a", "extra_unknown": "keep"})
	base := trackFromObj(map[string]any{"id": "a"})
	cur := trackFromObj(map[string]any{"id": "a", "title": "current"})

	got := codec.MergeTrack(nil, next, ptr(cur))
	if got.ID != "a" || got.Extra["extra_unknown"] != "keep" {
		t.Fatalf("base=nil 应直接采用 next：%+v", got)
	}
	got = codec.MergeTrack(ptr(base), next, nil)
	if got.ID != "a" || got.Extra["extra_unknown"] != "keep" {
		t.Fatalf("cur=nil 应直接采用 next：%+v", got)
	}
	// 返回值必须是 next 的克隆，后续修改 next 不应污染结果。
	next.Extra["extra_unknown"] = "changed"
	if got.Extra["extra_unknown"] != "keep" {
		t.Fatalf("返回值应与 next 隔离：%+v", got.Extra)
	}
}

func TestMergeTrackKeepsCurrentChangesWhenTaskDidNotTouchField(t *testing.T) {
	base := trackFromObj(map[string]any{
		"id": "a", "album": "旧专辑", "lrc_path": "/old.lrc",
		"manual": map[string]any{"done": false},
	})
	next := trackFromObj(map[string]any{
		"id": "a", "album": "旧专辑", "lrc_path": "/new.lrc",
		"manual": map[string]any{"done": false},
	})
	cur := trackFromObj(map[string]any{
		"id": "a", "album": "用户改过的专辑", "lrc_path": "/old.lrc",
		"manual": map[string]any{"done": true, "by": "user"},
	})

	got := codec.MergeTrack(ptr(base), next, ptr(cur))
	o := codec.Obj(got)
	if o["lrc_path"] != "/new.lrc" {
		t.Fatalf("任务修改的歌词路径应生效：%v", o)
	}
	if o["album"] != "用户改过的专辑" {
		t.Fatalf("任务未改动的 album 应保留当前值：%v", o)
	}
	manual, _ := o["manual"].(map[string]any)
	if manual["done"] != true || manual["by"] != "user" {
		t.Fatalf("任务未改动的 manual 应保留当前值：%v", o["manual"])
	}
}

func TestMergeTrackAppliesNextWhenTaskChangedField(t *testing.T) {
	base := trackFromObj(map[string]any{"id": "a", "perfect": false})
	next := trackFromObj(map[string]any{"id": "a", "perfect": true})
	cur := trackFromObj(map[string]any{
		"id": "a", "perfect": false,
		"verify": map[string]any{"status": "ok"},
	})

	got := codec.MergeTrack(ptr(base), next, ptr(cur))
	o := codec.Obj(got)
	if o["perfect"] != true {
		t.Fatalf("任务主动改动的字段应采用任务值：%v", o)
	}
	if _, ok := o["verify"].(map[string]any); !ok {
		t.Fatalf("当前库新增字段应保留：%v", o)
	}
}

func TestMergeTrackPreservesExplicitEmptyPresenceFromNext(t *testing.T) {
	base := trackFromObj(map[string]any{"id": "a"})
	next := trackFromObj(map[string]any{"id": "a", "auto_sig": ""})
	cur := trackFromObj(map[string]any{"id": "a"})

	got := codec.MergeTrack(ptr(base), next, ptr(cur))
	o := codec.Obj(got)
	if v, ok := o["auto_sig"]; !ok || v != "" {
		t.Fatalf("任务写入的空值出现位应随 next 生效：%v", o)
	}
}

func TestMergeTrackPresenceBitsAreThreeWayMerged(t *testing.T) {
	base := trackFromObj(map[string]any{"id": "a"})
	next := trackFromObj(map[string]any{"id": "a", "auto_sig": ""})
	cur := trackFromObj(map[string]any{"id": "a", "lyric_review": ""})

	got := codec.MergeTrack(ptr(base), next, ptr(cur))
	o := codec.Obj(got)
	if v, ok := o["auto_sig"]; !ok || v != "" {
		t.Fatalf("next 新增的出现位应生效：%v", o)
	}
	if v, ok := o["lyric_review"]; !ok || v != "" {
		t.Fatalf("cur 并发写入的出现位不能被 next 整字覆盖：%v", o)
	}

	baseWithBit := trackFromObj(map[string]any{"id": "a", "auto_sig": ""})
	nextCleared := trackFromObj(map[string]any{"id": "a"})
	curWithOther := trackFromObj(map[string]any{"id": "a", "auto_sig": "", "lyric_review": ""})
	got = codec.MergeTrack(ptr(baseWithBit), nextCleared, ptr(curWithOther))
	o = codec.Obj(got)
	if _, ok := o["auto_sig"]; ok {
		t.Fatalf("next 清除的出现位不应被 cur 保留：%v", o)
	}
	if v, ok := o["lyric_review"]; !ok || v != "" {
		t.Fatalf("cur 新增的出现位应保留：%v", o)
	}
}

func TestMergeTrackExtraUsesPerKeyThreeWayMerge(t *testing.T) {
	base := trackFromObj(map[string]any{"id": "a", "plugin_a": "old", "plugin_b": "same"})
	next := trackFromObj(map[string]any{"id": "a", "plugin_a": "task", "plugin_b": "same"})
	cur := trackFromObj(map[string]any{"id": "a", "plugin_a": "old", "plugin_b": "current", "plugin_c": "current-only"})

	got := codec.MergeTrack(ptr(base), next, ptr(cur))
	if got.Extra["plugin_a"] != "task" {
		t.Fatalf("任务修改的未知字段应采用 next：%v", got.Extra)
	}
	if got.Extra["plugin_b"] != "current" {
		t.Fatalf("任务未改动的未知字段应保留 cur：%v", got.Extra)
	}
	if got.Extra["plugin_c"] != "current-only" {
		t.Fatalf("当前库新增的未知字段应保留：%v", got.Extra)
	}

	// 任务删除未知键时不能被当前库复活。
	nextDeleted := trackFromObj(map[string]any{"id": "a", "plugin_a": "task"})
	curWithB := trackFromObj(map[string]any{"id": "a", "plugin_a": "old", "plugin_b": "current"})
	got = codec.MergeTrack(ptr(base), nextDeleted, ptr(curWithB))
	if _, ok := got.Extra["plugin_b"]; ok {
		t.Fatalf("任务删除的未知字段不应被当前库复活：%v", got.Extra)
	}
}

func TestMergeTrackDoesNotAliasCurrentExtra(t *testing.T) {
	base := trackFromObj(map[string]any{"id": "a", "plugin": map[string]any{"v": "base"}})
	next := trackFromObj(map[string]any{"id": "a", "plugin": map[string]any{"v": "base"}})
	cur := trackFromObj(map[string]any{"id": "a", "plugin": map[string]any{"v": "cur"}})

	got := codec.MergeTrack(ptr(base), next, ptr(cur))
	if got.Extra["plugin"].(map[string]any)["v"] != "cur" {
		t.Fatalf("嵌套未知值应保留 cur：%v", got.Extra)
	}
	cur.Extra["plugin"].(map[string]any)["v"] = "mutated"
	if got.Extra["plugin"].(map[string]any)["v"] != "cur" {
		t.Fatalf("合并结果不应与 cur 共享可变嵌套值：%v", got.Extra)
	}
}
