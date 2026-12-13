package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/tagio"
)

func TestWriteErrCKeepsFallbackAndAddsCode(t *testing.T) {
	rr := httptest.NewRecorder()
	WriteErrC(rr, 404, "audio_not_found", "音频文件不存在：a.flac", core.Obj{"name": "a.flac"})
	if rr.Code != 404 {
		t.Fatalf("status = %d, want 404", rr.Code)
	}
	var body core.Obj
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["error"] != "音频文件不存在：a.flac" || body["message"] != body["error"] {
		t.Fatalf("fallback message changed: %#v", body)
	}
	if body["code"] != "audio_not_found" {
		t.Fatalf("code = %#v", body["code"])
	}
	params, ok := body["params"].(map[string]any)
	if !ok || params["name"] != "a.flac" {
		t.Fatalf("params = %#v", body["params"])
	}
}

func TestWriteErrCOmitsParamsWhenEmpty(t *testing.T) {
	rr := httptest.NewRecorder()
	WriteErrC(rr, 400, "batch_too_large", "一次最多批量修改 20 首", nil)
	var body core.Obj
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, ok := body["params"]; ok {
		t.Fatalf("params should be omitted: %#v", body)
	}
}

func TestTagDetailCarriesKindAndField(t *testing.T) {
	err := error(&tagio.Error{
		Kind:    tagio.KindUnsupportedField,
		Format:  ".dsf",
		Field:   "lyrics",
		Message: "DSF 不支持写入歌词字段",
	})
	p := tagDetail(err)
	if p["detail_code"] != "tagio_unsupported_field" {
		t.Fatalf("detail_code = %#v", p["detail_code"])
	}
	if p["format"] != ".dsf" || p["field"] != "lyrics" {
		t.Fatalf("format/field = %#v", p)
	}
	if p["detail"] != "DSF 不支持写入歌词字段" {
		t.Fatalf("detail fallback = %#v", p["detail"])
	}
}

func TestCauseDetailCarriesDetailErrorCode(t *testing.T) {
	err := core.NewDetailError("lrc_write_io", errors.New("permission denied"), core.Obj{"path": "x.lrc"})
	p := causeDetail(fmt.Errorf("外层：%w", err))
	if p["detail_code"] != "lrc_write_io" || p["path"] != "x.lrc" {
		t.Fatalf("causeDetail = %#v", p)
	}
	if p["detail"] != "外层：permission denied" {
		t.Fatalf("detail 应保留外层事务结果 = %#v", p["detail"])
	}
	if p["detail_reason"] != "permission denied" {
		t.Fatalf("detail_reason 应保留内层原因 = %#v", p["detail_reason"])
	}
}

func TestWriteErrCAddsInternalDetailCodeWithoutMutatingInput(t *testing.T) {
	params := core.Obj{"detail": "磁盘已满"}
	rr := httptest.NewRecorder()
	WriteErrC(rr, 500, "mark_save_failed", "标记保存失败：磁盘已满", params)
	var body core.Obj
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	got, ok := body["params"].(map[string]any)
	if !ok || got["detail_code"] != core.InternalDetailCode || got["detail"] != "磁盘已满" {
		t.Fatalf("结构化明细 = %#v", body["params"])
	}
	if _, ok := params["detail_code"]; ok {
		t.Fatalf("WriteErrC 不应修改调用方 map：%#v", params)
	}
}

func TestWriteJSONEncodeFailureHasStableCode(t *testing.T) {
	rr := httptest.NewRecorder()
	WriteJSON(rr, 200, core.Obj{"bad": func() {}})
	if rr.Code != 500 {
		t.Fatalf("status = %d, want 500", rr.Code)
	}
	var body core.Obj
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body["code"] != "response_encode_failed" {
		t.Fatalf("code = %#v", body["code"])
	}
	params, ok := body["params"].(map[string]any)
	if !ok || params["detail_code"] != core.InternalDetailCode {
		t.Fatalf("params = %#v", body["params"])
	}
}
