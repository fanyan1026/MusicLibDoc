package app

import (
	"encoding/json"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
)

func TestTagEditUpdatesAndApplyFields(t *testing.T) {
	rec := map[string]any{"id": "t1", "album": "旧专辑", "album_artist_tag": "旧艺人", "artist": "旧歌手",
		"title": "旧标题", "track_no": "1", "dir_album": "旧专辑"}
	req := TagEditRequest{AlbumName: "新专辑", AlbumArtist: "新艺人", Artist: "新歌手",
		Title: "新标题", Track: "02", PerTrack: map[string]TagTrackEdit{"t1": {Title: "逐首标题", Track: "3"}}}
	updates := tagEditUpdates(codec.TrackFromObj(rec), req)
	want := map[string]string{"album": "新专辑", "album_artist": "新艺人", "artist": "新歌手", "title": "逐首标题", "track": "3"}
	for k, v := range want {
		if updates[k] != v {
			t.Fatalf("updates[%s]=%q，期望 %q（%v）", k, updates[k], v, updates)
		}
	}
	rec = codec.Obj(applyTagEditFields(codec.TrackFromObj(rec), updates))
	if core.Str(rec["album"]) != "新专辑" || core.Str(rec["album_name"]) != "新专辑" || rec["is_single"] != false {
		t.Fatalf("专辑字段回填不对：%v", rec)
	}
	if core.Str(rec["album_artist_tag"]) != "新艺人" || core.Str(rec["album_artist"]) != "新艺人" {
		t.Fatalf("专辑艺人回填不对：%v", rec)
	}
	if core.Str(rec["artist"]) != "新歌手" || core.Str(rec["artist_main"]) != "新歌手" || rec["artist_feat"] == nil {
		t.Fatalf("演唱者派生字段回填不对：%v", rec)
	}
	if core.Str(rec["title"]) != "逐首标题" || core.Str(rec["track_no"]) != "003" {
		t.Fatalf("标题/曲序回填不对：%v", rec)
	}
}

func TestApplyTagEditFieldsNormalizesTrackNo(t *testing.T) {
	for in, want := range map[string]string{"7/12": "007", "3": "003", "1-05": "005", "abc": ""} {
		rec := applyTagEditFields(codec.TrackFromObj(map[string]any{"id": "t1", "track_no": "001"}),
			map[string]string{"track": in})
		if rec.TrackNo != want {
			t.Fatalf("track %q 归一化后 track_no=%q，期望 %q", in, rec.TrackNo, want)
		}
	}
}

func TestTagEditNoopAndFailures(t *testing.T) {
	if tagEditUpdates(codec.TrackFromObj(map[string]any{"id": "t1"}), TagEditRequest{}) == nil {
		t.Fatal("无改动应返回空 map")
	}
	result := newTagEditResult(2)
	if result.Total != 2 || result.Failed == nil || result.FailedItems == nil {
		t.Fatalf("初始化结果不对：%#v", result)
	}
	f := &TagEditFail{Code: "x", Msg: "失败", Params: TagEditFailParams{Detail: "d"}}
	appendTagFail(&result.Failed, &result.FailedItems, codec.TrackFromObj(map[string]any{"name": "曲目"}), f)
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
	if _, fail := tagWriteTarget(codec.TrackFromObj(map[string]any{})); fail == nil || fail.Code != "tags_unsupported_format" {
		t.Fatalf("不支持格式应失败：%#v", fail)
	}
	if _, fail := tagWriteTarget(codec.TrackFromObj(map[string]any{"tag_writable": true})); fail == nil || fail.Code != "path_empty" {
		t.Fatalf("空路径应失败：%#v", fail)
	}
}

func TestTagEditOneSkipsAndDryRun(t *testing.T) {
	if _, _, fail, skipped := tagEditOne(codec.TrackFromObj(map[string]any{"id": "t1"}), TagEditRequest{}); fail != nil || !skipped {
		t.Fatalf("无改动应 skip：fail=%v skipped=%v", fail, skipped)
	}
	if _, _, fail, skipped := tagEditOne(codec.TrackFromObj(map[string]any{"id": "t1", "tag_writable": false}),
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
		if got := sameTrackNo(c.a, c.b); got != c.want {
			t.Fatalf("sameTrackNo(%q,%q)=%v，期望 %v", c.a, c.b, got, c.want)
		}
	}
}

// panic 路径必须释放已收集的封面 pin；正常路径仍由调用方 ReleasePins。
func TestApplyTagEditsReleasesPinsOnPanic(t *testing.T) {
	released := 0
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("应继续向上抛 panic")
			}
		}()
		calls := 0
		_ = applyTagEdits([]model.Track{codec.TrackFromObj(map[string]any{"id": "t1"}), codec.TrackFromObj(map[string]any{"id": "t2"})},
			func(t model.Track) (model.Track, func(), *TagEditFail, bool) {
				calls++
				if calls == 1 {
					return t, func() { released++ }, nil, false
				}
				panic("boom")
			})
	}()
	if released != 1 {
		t.Fatalf("panic 时应释放已收集的 pin，实际释放 %d 次", released)
	}

	released = 0
	res := applyTagEdits([]model.Track{codec.TrackFromObj(map[string]any{"id": "t1"})},
		func(t model.Track) (model.Track, func(), *TagEditFail, bool) {
			return t, func() { released++ }, nil, false
		})
	if released != 0 {
		t.Fatal("正常路径返回时不应提前释放 pin")
	}
	res.ReleasePins()
	if released != 1 {
		t.Fatalf("调用方释放后 pin 应执行一次，实际 %d", released)
	}
}

func TestApplyTagEditsStopsWhenLeaseLost(t *testing.T) {
	tracks := codec.TracksFromObj([]map[string]any{{"id": "t1"}, {"id": "t2"}, {"id": "t3"}})
	calls, aliveCalls := 0, 0
	res := applyTagEdits(tracks, func(t model.Track) (model.Track, func(), *TagEditFail, bool) {
		calls++
		return t, nil, nil, false
	}, func() bool {
		aliveCalls++
		return aliveCalls <= 2
	})
	if !res.Canceled || res.Changed != 2 || res.Skipped != 1 || calls != 2 || aliveCalls != 3 {
		t.Fatalf("租约失效后应停止写盘：canceled=%v changed=%d skipped=%d calls=%d aliveCalls=%d",
			res.Canceled, res.Changed, res.Skipped, calls, aliveCalls)
	}
}
