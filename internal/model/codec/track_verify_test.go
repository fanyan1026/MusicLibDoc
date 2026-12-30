package codec_test

import (
	"encoding/json"
	. "github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/model/codec"
	"github.com/fanyan1026/MusicLibDoc/internal/model/state"
	"testing"
)

func TestTrackVerifyRoundTripPreservesZeroAndExtra(t *testing.T) {
	src := map[string]any{
		"id": "t1",
		"verify": map[string]any{
			"status": "wrong", "sim": 0.0, "source": "", "detail": "",
			"at": float64(1700000000), "rules": "r1", "sig": "abc",
			"legacy_flag": true,
		},
	}
	tr := codec.TrackFromObj(src)
	if tr.Verify == nil || tr.Verify.Status != "wrong" || tr.Verify.Sim != 0 || tr.Verify.At != 1700000000 ||
		tr.Verify.Rules != "r1" || tr.Verify.Sig != "abc" || tr.Verify.Extra["legacy_flag"] != true {
		t.Fatalf("verify 解析不对：%#v", tr.Verify)
	}
	got := codec.Obj(tr)["verify"]
	gotMap, ok := got.(map[string]any)
	if !ok {
		t.Fatalf("verify 转回类型不对：%T", got)
	}
	if _, ok := gotMap["sim"]; !ok {
		t.Fatal("原始 map 中存在的零值 sim 不应丢失")
	}
	if _, ok := gotMap["detail"]; !ok {
		t.Fatal("原始 map 中存在的空 detail 不应丢失")
	}
	if gotMap["legacy_flag"] != true {
		t.Fatalf("verify 未知字段丢失：%#v", gotMap)
	}
	js, err := codec.MarshalTrack(tr)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Verify map[string]any `json:"verify"`
	}
	if err := json.Unmarshal(js, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Verify["status"] != "wrong" || decoded.Verify["legacy_flag"] != true {
		t.Fatalf("JSON 序列化丢失 verify 字段：%s", js)
	}
}

func TestTrackVerifyMinimalAndProgrammatic(t *testing.T) {
	// 空 verify 与旧协议一致：不保留非 nil 指针，避免 struct JSON 多出 "verify":{}。
	empty := codec.TrackFromObj(map[string]any{"id": "t1", "verify": map[string]any{}})
	if empty.Verify != nil {
		t.Fatal("空 verify map 应归一为 nil")
	}
	rawEmpty, err := codec.MarshalTrack(empty)
	if err != nil {
		t.Fatal(err)
	}
	if string(rawEmpty) != `{"id":"t1"}` {
		t.Fatalf("空 verify 的 Track JSON 应省略 verify，实际 %s", rawEmpty)
	}
	// API 取的是 codec.Obj(Track)：raw 里残留的空 verify:{} 也必须被清掉，不能只靠 struct json。
	if obj := codec.Obj(empty); func() bool { _, has := obj["verify"]; return has }() {
		t.Fatalf("空 verify 的 codec.Obj(Track) 不应输出 verify 键：%#v", obj)
	}
	// 空结构体写回同样视为没有结论，不输出空对象。
	zero := codec.TrackFromObj(map[string]any{"id": "t1"})
	zero.Verify = &TrackVerify{}
	if _, has := codec.Obj(zero)["verify"]; has {
		t.Fatalf("零值 TrackVerify 不应输出 verify 键：%#v", codec.Obj(zero))
	}

	tr := codec.TrackFromObj(map[string]any{"id": "t1", "verify": map[string]any{"status": "ok"}})
	if got := codec.Obj(tr)["verify"].(map[string]any); len(got) != 1 || got["status"] != "ok" {
		t.Fatalf("最小 verify 往返不应补键：%#v", got)
	}
	tr.Verify = &TrackVerify{Status: "warn", Extra: map[string]any{"matched": true}}
	got := codec.Obj(tr)["verify"].(map[string]any)
	if got["status"] != "warn" || got["matched"] != true {
		t.Fatalf("结构体写入 verify 输出不对：%#v", got)
	}
}

func TestTrackJSONUnmarshalNormalizesEmptyVerify(t *testing.T) {
	tr, err := codec.UnmarshalTrack([]byte(`{"id":"t1","verify":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	if tr.Verify != nil {
		t.Fatalf("直接反序列化空 verify 应归一为 nil：%#v", tr.Verify)
	}
	out, err := codec.MarshalTrack(tr)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != `{"id":"t1"}` {
		t.Fatalf("空 verify 直接序列化应省略，实际 %s", out)
	}
	// 直接构造的零值结构体同样不能输出 verify:{}。
	zero := Track{ID: "t1", Review: state.Review{Verify: &TrackVerify{}}}
	out, err = codec.MarshalTrack(zero)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != `{"id":"t1"}` {
		t.Fatalf("零值 TrackVerify 直接序列化应省略，实际 %s", out)
	}

	full, err := codec.UnmarshalTrack([]byte(`{"id":"t2","verify":{"status":"ok","legacy_flag":true}}`))
	if err != nil {
		t.Fatal(err)
	}
	if full.Verify == nil || full.Verify.Status != "ok" || full.Verify.Extra["legacy_flag"] != true {
		t.Fatalf("非空 verify 反序列化不应丢失字段：%#v", full.Verify)
	}
}

func TestTrackVerifyNewRoundTripKeepsInt64At(t *testing.T) {
	tr := codec.TrackFromObj(map[string]any{"id": "t1"})
	tr.Verify = NewTrackVerify("ok", 1, "QQ音乐", "detail", 1797946715, "1.8.38", "sig")
	// 写库路径会走 Obj -> TrackFromObj，int64 的 at 不能在往返时退化为 0。
	got := codec.TrackFromObj(codec.Obj(tr))
	if got.Verify == nil || got.Verify.At != 1797946715 {
		t.Fatalf("verify.at 往返丢失：%#v", got.Verify)
	}
}

func TestTrackFromObjDropsInvalidVerifyValues(t *testing.T) {
	cases := []map[string]any{
		{"id": "t1", "verify": nil},
		{"id": "t1", "verify": "bad"},
		{"id": "t1", "verify": []any{map[string]any{"status": "ok"}}},
	}
	for _, raw := range cases {
		tr := codec.TrackFromObj(raw)
		if tr.Verify != nil {
			t.Fatalf("非法 verify 不应解析成结构体：%#v", tr.Verify)
		}
		obj := codec.Obj(tr)
		if _, has := obj["verify"]; has {
			t.Fatalf("非法 verify 不应透传到 Obj()：%#v", obj)
		}
		out, err := codec.MarshalTrack(tr)
		if err != nil {
			t.Fatal(err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(out, &decoded); err != nil {
			t.Fatal(err)
		}
		if _, has := decoded["verify"]; has {
			t.Fatalf("非法 verify 不应出现在 JSON：%s", out)
		}
	}
	direct, err := codec.UnmarshalTrack([]byte(`{"id":"t1","verify":null}`))
	if err != nil {
		t.Fatal(err)
	}
	if direct.Verify != nil {
		t.Fatalf("verify:null 反序列化应归一为 nil：%#v", direct.Verify)
	}
	if _, has := codec.Obj(direct)["verify"]; has {
		t.Fatalf("verify:null 不应保留在 raw：%#v", codec.Obj(direct))
	}
}
