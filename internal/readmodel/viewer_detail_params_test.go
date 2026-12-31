package readmodel

import (
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestViewerDetailParamsCannotBeOverridden(t *testing.T) {
	in := model.NoteParams{
		"detail_code": "raw_internal_path",
		"detail":      "/vol1/secret/path",
		"detail_text": "raw error",
		"dir":         "Album",
	}
	got := ViewerDetailParams(in)
	if got["detail_code"] != core.InternalDetailCode {
		t.Fatalf("detail_code 必须从 internal_error 派生，实际 %v", got["detail_code"])
	}
	if _, ok := got["detail"]; ok {
		t.Fatalf("detail 不应透传给访客：%v", got)
	}
	if _, ok := got["detail_text"]; ok {
		t.Fatalf("detail_text 不应透传给访客：%v", got)
	}
	if got["dir"] != "Album" {
		t.Fatalf("安全参数应保留：%v", got)
	}
	if in["detail_code"] != "raw_internal_path" {
		t.Fatalf("不能就地修改入参：%v", in)
	}
}
