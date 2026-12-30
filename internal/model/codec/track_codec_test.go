package codec_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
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
		ID:       "t1",
		Verify:   &model.TrackVerify{Status: "ok", Extra: map[string]any{"legacy_v": true}},
		Compare:  &model.TrackCompare{Verdict: "match", Extra: map[string]any{"legacy_c": "v"}},
		Lossless: &model.TrackLossless{Level: "ok", Extra: map[string]any{"legacy_l": "v"}},
	}
	got := normalizeJSON(t, json.RawMessage(mustMarshalTrack(t, tr)))
	verify, _ := got["verify"].(map[string]any)
	compare, _ := got["compare"].(map[string]any)
	lossless, _ := got["lossless"].(map[string]any)
	if verify["legacy_v"] != true || compare["legacy_c"] != "v" || lossless["legacy_l"] != "v" {
		t.Fatalf("嵌套未知键在 JSON 中丢失：%#v", got)
	}
}
