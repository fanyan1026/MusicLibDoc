package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/httpkit"
)

// 已登记的错误码必须带 kind，同时保留旧的 code/message/error 字段不变。
func TestWriteErrCEmitsKindForRegisteredCode(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteErrC(rec, 409, "intake_target_exists", "新位置已经有同名文件", nil)

	if rec.Code != 409 {
		t.Fatalf("状态码应保持 409，实际 %d", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是合法 JSON：%v", err)
	}
	if body["kind"] != "manual" {
		t.Fatalf("intake_target_exists 应输出 manual，实际 %v", body["kind"])
	}
	if body["code"] != "intake_target_exists" {
		t.Fatalf("旧 code 字段必须保留，实际 %v", body["code"])
	}
	if body["message"] != "新位置已经有同名文件" || body["error"] != "新位置已经有同名文件" {
		t.Fatalf("旧中文兜底字段必须保留：%v", body)
	}
}

// 未登记的码不能出现 kind 字段，避免前端误读成某一类。
func TestWriteErrCOmitsKindForUnknownCode(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteErrC(rec, 500, "scan_save_failed", "曲库保存失败", nil)

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是合法 JSON：%v", err)
	}
	if _, ok := body["kind"]; ok {
		t.Fatalf("未登记错误码不应输出 kind：%v", body)
	}
	if body["code"] != "scan_save_failed" {
		t.Fatalf("code 字段必须保留，实际 %v", body["code"])
	}
}

// 入库错误经 intakeHandlerError 透出时同样带分类，且 500/409 状态不被改动。
func TestWriteIntakeErrorCarriesKind(t *testing.T) {
	cases := []struct {
		fail *app.IntakeError
		kind string
	}{
		{&app.IntakeError{Status: 500, Code: "intake_revert_partial_io", Msg: "撤销部分完成"}, "transient"},
		{&app.IntakeError{Status: 409, Code: "intake_revert_partial", Msg: "撤销未完成"}, "manual"},
		{&app.IntakeError{Status: 404, Code: "intake_record_not_found", Msg: "找不到记录"}, "fatal"},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		httpkit.WriteHandlerError(rec, intakeHandlerError(c.fail))
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("响应不是合法 JSON：%v", err)
		}
		if rec.Code != c.fail.Status {
			t.Fatalf("%s 状态码应保持 %d，实际 %d", c.fail.Code, c.fail.Status, rec.Code)
		}
		if body["kind"] != c.kind {
			t.Fatalf("%s 应输出 kind=%s，实际 %v", c.fail.Code, c.kind, body["kind"])
		}
	}
}
