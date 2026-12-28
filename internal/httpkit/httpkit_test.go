package httpkit

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/model"
)

func TestWriteJSONEncodesAndSetsHeaders(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteJSON(rec, http.StatusCreated, map[string]string{"hello": "世界"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("status=%d", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type=%q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control=%q", got)
	}
	if !strings.Contains(rec.Body.String(), "世界") {
		t.Fatalf("body=%s", rec.Body.String())
	}
}

func TestWriteJSONEncodeFailureReturnsStructured500(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteJSON(rec, http.StatusOK, make(chan int))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status=%d", rec.Code)
	}
	var body ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("响应不是完整 JSON: %v; body=%s", err, rec.Body.String())
	}
	if body.OK || body.Code != "response_encode_failed" {
		t.Fatalf("响应体=%+v", body)
	}
}

func TestWriteErrCKeepsKindAndNormalizesParams(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteErrC(rec, http.StatusConflict, "too_many_jobs", "排队过多", model.NoteParams{"detail": "busy"})
	var body ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if body.OK || body.Code != "too_many_jobs" || body.Kind != string(core.ErrKindTransient) {
		t.Fatalf("响应体=%+v", body)
	}
	params, _ := body.Params.(map[string]any)
	if params["detail"] != "busy" || params["detail_code"] != core.InternalDetailCode {
		t.Fatalf("params=%#v", body.Params)
	}
}

func TestWriteErrCEmptyParamsOmitted(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteErrC(rec, http.StatusBadRequest, "body_invalid_json", "坏请求", model.NoteParams{})
	var raw map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if _, ok := raw["params"]; ok {
		t.Fatalf("空 params 不应输出：%s", rec.Body.String())
	}
}

func TestWriteErrEUsesAppErrorOrFallback(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteErrE(rec, http.StatusBadRequest, errors.New("boom"), "bad_request")
	var body ErrorResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body.Code != "bad_request" || body.Message != "boom" {
		t.Fatalf("普通错误兜底不符：%+v", body)
	}

	rec = httptest.NewRecorder()
	appErr := core.NewAppError("body_too_large", "太大", model.NoteParams{"limit_mb": 4})
	WriteErrE(rec, http.StatusRequestEntityTooLarge, appErr, "bad_request")
	body = ErrorResponse{}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body.Code != "body_too_large" {
		t.Fatalf("领域错误未保留 code：%+v", body)
	}
}
