package model

import (
	"encoding/json"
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
	tr := TrackFromObj(src)
	if tr.Verify == nil || tr.Verify.Status != "wrong" || tr.Verify.Sim != 0 || tr.Verify.At != 1700000000 ||
		tr.Verify.Rules != "r1" || tr.Verify.Sig != "abc" || tr.Verify.Extra["legacy_flag"] != true {
		t.Fatalf("verify 解析不对：%#v", tr.Verify)
	}
	got := tr.Obj()["verify"]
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
	js, err := json.Marshal(tr)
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
	empty := TrackFromObj(map[string]any{"id": "t1", "verify": map[string]any{}})
	if empty.Verify != nil {
		t.Fatal("空 verify map 应归一为 nil")
	}
	rawEmpty, err := json.Marshal(empty)
	if err != nil {
		t.Fatal(err)
	}
	if string(rawEmpty) != `{"id":"t1"}` {
		t.Fatalf("空 verify 的 Track JSON 应省略 verify，实际 %s", rawEmpty)
	}

	tr := TrackFromObj(map[string]any{"id": "t1", "verify": map[string]any{"status": "ok"}})
	if got := tr.Obj()["verify"].(map[string]any); len(got) != 1 || got["status"] != "ok" {
		t.Fatalf("最小 verify 往返不应补键：%#v", got)
	}
	tr.Verify = &TrackVerify{Status: "warn", Extra: map[string]any{"matched": true}}
	got := tr.Obj()["verify"].(map[string]any)
	if got["status"] != "warn" || got["matched"] != true {
		t.Fatalf("结构体写入 verify 输出不对：%#v", got)
	}
}

func TestTrackVerifyNewRoundTripKeepsInt64At(t *testing.T) {
	tr := TrackFromObj(map[string]any{"id": "t1"})
	tr.Verify = NewTrackVerify("ok", 1, "QQ音乐", "detail", 1797946715, "1.8.38", "sig")
	// 写库路径会走 Obj -> TrackFromObj，int64 的 at 不能在往返时退化为 0。
	got := TrackFromObj(tr.Obj())
	if got.Verify == nil || got.Verify.At != 1797946715 {
		t.Fatalf("verify.at 往返丢失：%#v", got.Verify)
	}
}
