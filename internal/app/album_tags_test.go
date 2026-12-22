package app

import (
	"encoding/json"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestTagEditUpdatesAndApplyFields(t *testing.T) {
	rec := map[string]any{"id": "t1", "album": "旧专辑", "album_artist_tag": "旧艺人", "artist": "旧歌手",
		"title": "旧标题", "track_no": "1", "dir_album": "旧专辑"}
	req := TagEditRequest{AlbumName: "新专辑", AlbumArtist: "新艺人", Artist: "新歌手",
		Title: "新标题", Track: "02", PerTrack: map[string]TagTrackEdit{"t1": {Title: "逐首标题", Track: "3"}}}
	updates := TagEditUpdates(model.TrackFromObj(rec), req)
	want := map[string]string{"album": "新专辑", "album_artist": "新艺人", "artist": "新歌手", "title": "逐首标题", "track": "3"}
	for k, v := range want {
		if updates[k] != v {
			t.Fatalf("updates[%s]=%q，期望 %q（%v）", k, updates[k], v, updates)
		}
	}
	rec = ApplyTagEditFields(model.TrackFromObj(rec), updates).Obj()
	if core.Str(rec["album"]) != "新专辑" || core.Str(rec["album_name"]) != "新专辑" || rec["is_single"] != false {
		t.Fatalf("专辑字段回填不对：%v", rec)
	}
	if core.Str(rec["album_artist_tag"]) != "新艺人" || core.Str(rec["album_artist"]) != "新艺人" {
		t.Fatalf("专辑艺人回填不对：%v", rec)
	}
	if core.Str(rec["artist"]) != "新歌手" || core.Str(rec["artist_main"]) != "新歌手" || rec["artist_feat"] == nil {
		t.Fatalf("演唱者派生字段回填不对：%v", rec)
	}
	if core.Str(rec["title"]) != "逐首标题" || core.Str(rec["track_no"]) != "3" {
		t.Fatalf("标题/曲序回填不对：%v", rec)
	}
}

func TestTagEditNoopAndFailures(t *testing.T) {
	if TagEditUpdates(model.TrackFromObj(map[string]any{"id": "t1"}), TagEditRequest{}) == nil {
		t.Fatal("无改动应返回空 map")
	}
	result := NewTagEditResult(2)
	if result.Total != 2 || result.Failed == nil || result.FailedItems == nil {
		t.Fatalf("初始化结果不对：%#v", result)
	}
	f := &TagEditFail{Code: "x", Msg: "失败", Params: TagEditFailParams{Detail: "d"}}
	AppendTagFail(&result.Failed, &result.FailedItems, model.TrackFromObj(map[string]any{"name": "曲目"}), f)
	if len(result.Failed) != 1 || len(result.FailedItems) != 1 || result.FailedItems[0].Params.Name != "曲目" || result.FailedItems[0].Params.Detail != "d" {
		t.Fatalf("失败记账不对：%#v", result)
	}
	var pins TagPins
	called := false
	pins.Add(func() { called = true })
	pins.Add(nil)
	pins.Release()
	if !called {
		t.Fatal("pin 未执行")
	}
	if _, fail := TagWriteTarget(model.TrackFromObj(map[string]any{})); fail == nil || fail.Code != "tags_unsupported_format" {
		t.Fatalf("不支持格式应失败：%#v", fail)
	}
	if _, fail := TagWriteTarget(model.TrackFromObj(map[string]any{"tag_writable": true})); fail == nil || fail.Code != "path_empty" {
		t.Fatalf("空路径应失败：%#v", fail)
	}
}

func TestTagEditOneSkipsAndDryRun(t *testing.T) {
	if _, _, fail, skipped := TagEditOne(model.TrackFromObj(map[string]any{"id": "t1"}), TagEditRequest{}); fail != nil || !skipped {
		t.Fatalf("无改动应 skip：fail=%v skipped=%v", fail, skipped)
	}
	if _, _, fail, skipped := TagEditOne(model.TrackFromObj(map[string]any{"id": "t1", "tag_writable": false}),
		TagEditRequest{Title: "新标题", DryRun: true}); fail == nil || skipped {
		t.Fatalf("不可写格式应 fail：%v", fail)
	}
}

func TestTagEditFailParamsJSON(t *testing.T) {
	if tagParamsJSON(TagEditFailParams{}) != nil {
		t.Fatal("空参数应序列化为 nil")
	}
	raw := tagParamsJSON(TagEditFailParams{Name: "曲目", Detail: "读取失败", DetailCode: "cover_decode_failed", Max: 5})
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("解码失败：%v", err)
	}
	if got["name"] != "曲目" || got["detail"] != "读取失败" || got["detail_code"] != "cover_decode_failed" || got["max"] != float64(5) {
		t.Fatalf("参数 JSON 不对：%v", got)
	}
	if _, ok := got["format"]; ok {
		t.Fatalf("空字段应省略：%v", got)
	}
}

func TestSameTrackNo(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"1", "01", true}, {"1", "1", true}, {"1", "2", false}, {"", "", true}} {
		if got := SameTrackNo(c.a, c.b); got != c.want {
			t.Fatalf("SameTrackNo(%q,%q)=%v，期望 %v", c.a, c.b, got, c.want)
		}
	}
}
