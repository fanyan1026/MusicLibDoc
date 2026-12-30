package codec_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/model/state"
)

// legacyRichTrack 覆盖历史 JSON 中常见的空值键、未知键、嵌套状态对象、
// 数值/字符串混用与空数组，是 TrackRecord 兼容契约的黄金输入。
func legacyRichTrack() map[string]any {
	return map[string]any{
		"id": "t1", "path": "/m/a.flac", "title": "晴天", "duration": 269.5,
		"disc_no": "2", "year": "2005",
		"album_name": "", "is_single": false, "tag_writable": false, "mtime": float64(0),
		"artist_feat": []any{}, "sig": "", "rules": "",
		"manual":   map[string]any{"instrumental": false, "perfect": true, "legacy": float64(1)},
		"verify":   map[string]any{"status": "", "sim": float64(0), "source": "", "legacy_v": "x"},
		"compare":  map[string]any{"verdict": "", "cov": float64(0), "sig": nil, "legacy_c": true},
		"lossless": map[string]any{"level": "", "cutoff_hz": float64(0), "reasons": []any{}, "legacy_l": "y"},
		"issues":   []any{}, "fixed_actions": []any{},
		"custom_top": map[string]any{"k": "v"},
	}
}

func legacyRichTrackExpected() map[string]any {
	return map[string]any{
		"id": "t1", "path": "/m/a.flac", "title": "晴天", "duration": 269.5,
		"disc": "2", "year": "2005",
		"album_name": "", "is_single": false, "tag_writable": false, "mtime": float64(0),
		"artist_feat": []any{}, "sig": "", "rules": "",
		"manual":   map[string]any{"instrumental": false, "perfect": true, "legacy": float64(1)},
		"verify":   map[string]any{"status": "", "sim": float64(0), "source": "", "legacy_v": "x"},
		"compare":  map[string]any{"verdict": "", "cov": float64(0), "sig": nil, "legacy_c": true},
		"lossless": map[string]any{"level": "", "cutoff_hz": float64(0), "reasons": []any{}, "legacy_l": "y"},
		"issues":   []any{}, "fixed_actions": []any{},
		"custom_top": map[string]any{"k": "v"},
	}
}

func normalizeJSON(t *testing.T, v any) map[string]any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return out
}

func TestTrackLegacyShapeGolden(t *testing.T) {
	src := legacyRichTrack()
	want := legacyRichTrackExpected()

	tr := codec.TrackFromObj(src)
	for name, got := range map[string]any{
		"Obj":     codec.Obj(tr),
		"Marshal": json.RawMessage(mustMarshalTrack(t, tr)),
		"Record":  json.RawMessage(mustMarshalRecord(t, codec.FromTrack(tr))),
	} {
		normalized := normalizeJSON(t, got)
		if !reflect.DeepEqual(normalized, want) {
			t.Fatalf("%s 输出与旧形状不一致：\ngot =%#v\nwant=%#v", name, normalized, want)
		}
		if _, has := normalized["disc_no"]; has {
			t.Fatalf("%s 不应输出历史别名 disc_no", name)
		}
		if _, has := normalized["audioReadFailed"]; has {
			t.Fatalf("%s 不应输出音频读取瞬时标记", name)
		}
	}

	rec := codec.FromTrack(tr)
	raw, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	var decoded codec.TrackRecord
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(normalizeJSON(t, decoded), want) {
		t.Fatalf("TrackRecord JSON 往返丢失形状：%s", raw)
	}
}

func mustMarshalTrack(t *testing.T, tr model.Track) []byte {
	t.Helper()
	b, err := codec.MarshalTrack(tr)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func mustMarshalRecord(t *testing.T, rec codec.TrackRecord) []byte {
	t.Helper()
	b, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestTrackNestedNullAndInvalidLegacyShapes(t *testing.T) {
	src := map[string]any{
		"id": "t1", "year": float64(2005),
		"verify": nil, "compare": nil, "lossless": nil,
		"manual": map[string]any{}, "issues": nil,
	}
	tr := codec.TrackFromObj(src)
	if tr.Verify != nil || tr.Issues != nil {
		t.Fatalf("verify:null/issues:null 应归为缺失：%#v", tr)
	}
	got := normalizeJSON(t, codec.Obj(tr))
	want := map[string]any{
		"id": "t1", "year": float64(2005),
		"compare": nil, "lossless": nil,
		"manual": map[string]any{},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("嵌套 null 形状不一致：\ngot =%#v\nwant=%#v", got, want)
	}
	if _, has := got["verify"]; has {
		t.Fatal("verify:null 不应保留")
	}
	if _, has := got["issues"]; has {
		t.Fatal("issues:null 不应输出")
	}
}

func TestTrackStateHelpersManagePresenceShape(t *testing.T) {
	var tr model.Track
	tr.SetLossless(&model.TrackLossless{Level: "fake", CutoffHz: 16000})
	if !tr.HasLossless() {
		t.Fatal("SetLossless 后 HasLossless 应为 true")
	}
	got := normalizeJSON(t, codec.Obj(tr))
	if got["lossless"].(map[string]any)["level"] != "fake" {
		t.Fatalf("SetLossless 未输出结论：%#v", got)
	}
	// 有出现位时 MarshalTrack 走 map 路径，必须同样保留结论。
	if jsonGot := normalizeJSON(t, json.RawMessage(mustMarshalTrack(t, tr))); !reflect.DeepEqual(jsonGot, got) {
		t.Fatalf("SetLossless 后 MarshalTrack 与 Obj 不一致：%#v vs %#v", jsonGot, got)
	}
	tr.ClearLossless()
	if tr.HasLossless() {
		t.Fatal("ClearLossless 后 HasLossless 应为 false")
	}
	if _, has := codec.Obj(tr)["lossless"]; has {
		t.Fatalf("ClearLossless 后不应再输出 lossless：%#v", codec.Obj(tr))
	}
	if _, has := normalizeJSON(t, json.RawMessage(mustMarshalTrack(t, tr)))["lossless"]; has {
		t.Fatal("ClearLossless 后 MarshalTrack 不应输出 lossless")
	}
	tr.SetLossless(nil)
	if tr.Lossless != nil || tr.HasLossless() {
		t.Fatalf("SetLossless(nil) 应清空：%#v", tr.Lossless)
	}

	// 历史 lossless:null 记录先保留 null 形状，经 ClearLossless 才真正移除。
	legacy := codec.TrackFromObj(map[string]any{"id": "t1", "lossless": nil})
	if !legacy.HasLossless() {
		t.Fatal("lossless:null 应保留出现位")
	}
	if v, has := codec.Obj(legacy)["lossless"]; !has || v != nil {
		t.Fatalf("lossless:null 输出形状不对：%#v", codec.Obj(legacy))
	}
	legacy.ClearLossless()
	if legacy.HasLossless() {
		t.Fatal("ClearLossless 应清除历史 null 出现位")
	}
	if _, has := codec.Obj(legacy)["lossless"]; has {
		t.Fatalf("清除后不应输出 lossless：%#v", codec.Obj(legacy))
	}

	tr.SetCompare(&model.TrackCompare{Verdict: "match", Extra: map[string]any{"legacy": true}})
	got = normalizeJSON(t, codec.Obj(tr))
	if got["compare"].(map[string]any)["verdict"] != "match" {
		t.Fatalf("SetCompare 未输出结论：%#v", got)
	}
	tr.ClearCompare()
	if tr.Compare != nil {
		t.Fatal("ClearCompare 后应无 compare")
	}
	if _, has := codec.Obj(tr)["compare"]; has {
		t.Fatalf("ClearCompare 后不应输出 compare：%#v", codec.Obj(tr))
	}
	tr.SetCompare(&model.TrackCompare{})
	if _, has := codec.Obj(tr)["compare"]; !has {
		t.Fatal("显式空 compare 对象应保留出现形状")
	}
	tr.SetCompare(nil)
	if tr.Compare != nil {
		t.Fatal("SetCompare(nil) 应清空 compare")
	}

	tr.SetVerify(&model.TrackVerify{Status: "ok", Extra: map[string]any{"legacy": "v"}})
	got = normalizeJSON(t, codec.Obj(tr))
	if got["verify"].(map[string]any)["status"] != "ok" || got["verify"].(map[string]any)["legacy"] != "v" {
		t.Fatalf("SetVerify 未输出结论：%#v", got)
	}
	tr.ClearVerify()
	if tr.Verify != nil {
		t.Fatal("ClearVerify 后应无 verify")
	}
	if _, has := codec.Obj(tr)["verify"]; has {
		t.Fatalf("ClearVerify 后不应输出 verify：%#v", codec.Obj(tr))
	}
	tr.SetVerify(nil)
	if tr.Verify != nil {
		t.Fatal("SetVerify(nil) 应清空 verify")
	}
}

func TestTrackFastPathAndMapPathAgreeOnSemantics(t *testing.T) {
	tr := model.Track{ID: "t1", Path: "/m/a.flac", Title: "晴天", Artist: "周杰伦", Duration: 269.5}
	fast := normalizeJSON(t, json.RawMessage(mustMarshalTrack(t, tr)))
	slow := normalizeJSON(t, codec.Obj(tr))
	if !reflect.DeepEqual(fast, slow) {
		t.Fatalf("快路径与 map 路径不一致：fast=%#v slow=%#v", fast, slow)
	}
}

func TestTrackMarshalJSONVerifiesExtraAndCompareLosslessExtra(t *testing.T) {
	tr := model.Track{
		ID: "t1", Review: state.Review{Verify: &model.TrackVerify{Status: "ok", Extra: map[string]any{"legacy_v": true}},
			Compare: &model.TrackCompare{Verdict: "match", Extra: map[string]any{"legacy_c": "v"}}}, LosslessState: state.LosslessState{Lossless: &model.TrackLossless{Level: "ok", Extra: map[string]any{"legacy_l": "v"}}},
	}
	got := normalizeJSON(t, json.RawMessage(mustMarshalTrack(t, tr)))
	verify, _ := got["verify"].(map[string]any)
	compare, _ := got["compare"].(map[string]any)
	lossless, _ := got["lossless"].(map[string]any)
	if verify["legacy_v"] != true || compare["legacy_c"] != "v" || lossless["legacy_l"] != "v" {
		t.Fatalf("嵌套未知键在 JSON 中丢失：%#v", got)
	}
}
