package app

import (
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
)

func TestIntakePathHelpers(t *testing.T) {
	root := filepath.Join("vol", "music")
	if !PathWithin(root, filepath.Join(root, "a", "b.flac")) {
		t.Fatal("库内路径应通过")
	}
	if PathWithin(root, filepath.Join("vol", "other", "a.flac")) {
		t.Fatal("库外路径不应通过")
	}
	if !sameCleanPath(" /vol/a ", "/vol/a") {
		t.Fatal("等价路径应相同")
	}
	if sameCleanPath("", "/vol/a") {
		t.Fatal("空路径不应相同")
	}
	old := []string{"/old/a.lrc", "/old/cover.jpg"}
	got := RepathedSidecars(old, "/old/a.flac", []string{"/new/a.lrc"})
	if len(got) != 2 || got[0] != "/old/cover.jpg" || got[1] != "/new/a.lrc" {
		t.Fatalf("sidecar 重排不对：%v", got)
	}
}

func TestIntakeNotesAndOutcome(t *testing.T) {
	note, parts := intakeRevertNotes("/inbox/a.flac", []string{"lrc"}, []string{"cover"}, []string{"shared"})
	if note == "" || len(parts) != 4 {
		t.Fatalf("撤销备注不对：%q %v", note, parts)
	}
	e := intake.Entry{ID: "i1", Note: "旧备注", NoteParts: []intake.NotePart{{Text: "旧片段", Code: "old"}}}
	out := organize.Outcome{Status: organize.ExecPlaced, Note: "落位", Notes: []organize.NotePart{{Text: "细节", Code: "c"}}}
	note, parts = intakeMoveNotes(e, out, "/music/new.flac")
	if note == "" || len(parts) != 3 || parts[len(parts)-1].Code != "c" {
		t.Fatalf("移动备注不对：%q %v", note, parts)
	}
	resp := OutcomeResponse(out)
	if resp["status"] != organize.ExecPlaced || resp["note_code"] != "c" {
		t.Fatalf("outcome 响应不对：%v", resp)
	}
	multi := OutcomeResponse(organize.Outcome{Status: organize.ExecPlaced,
		Notes: []organize.NotePart{{Text: "a", Code: "a"}, {Text: "b", Code: "b"}}})
	if _, ok := multi["note_parts"].([]interface{}); !ok {
		t.Fatalf("多段备注应输出 note_parts：%v", multi)
	}
}

func TestIntakeErrorDefaults(t *testing.T) {
	f := &IntakeError{Code: "x", Msg: "失败", Params: core.Obj{"n": 1}}
	if f.Code != "x" || f.Msg != "失败" || f.Params["n"] != 1 {
		t.Fatalf("IntakeError 字段不对：%#v", f)
	}
}

func TestIntakeCommandValidation(t *testing.T) {
	if _, fail := RevertIntake(""); fail == nil || fail.Code != "intake_record_id_missing" {
		t.Fatalf("撤销缺 id 应失败：%#v", fail)
	}
	if fail := ForgetIntake(""); fail == nil || fail.Code != "intake_record_id_missing" {
		t.Fatalf("忽略缺 id 应失败：%#v", fail)
	}
	if fail := MarkIntake("x", "bad"); fail == nil || fail.Code != "intake_review_invalid" {
		t.Fatalf("非法 review 应失败：%#v", fail)
	}
	if _, fail := MoveIntake("", ""); fail == nil || fail.Code != "intake_move_fields_missing" {
		t.Fatalf("移动缺字段应失败：%#v", fail)
	}
}

func TestOrganizeHelpers(t *testing.T) {
	if cfg := OrganizeCfg(nil); cfg == nil {
		t.Fatal("OrganizeCfg 应返回配置")
	}
	if IntakeTagTarget("") || IntakeTagTarget(".") {
		t.Fatal("空路径不应命中入库账本")
	}
	_ = IntakeTagTarget("/vol/music/a.flac")
	_ = OrganizeCfg(core.Obj{"organize": core.Obj{"root": "/vol/music", "template": "{艺人}/{专辑}"}})
}
