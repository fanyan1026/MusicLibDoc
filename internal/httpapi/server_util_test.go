package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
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
