package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/app"
	"github.com/fanyan1026/MusicLibDoc/internal/core"
	"github.com/fanyan1026/MusicLibDoc/internal/tagio"
)

func TestWriteErrCKeepsFallbackAndAddsCode(t *testing.T) {
	rr := httptest.NewRecorder()
	WriteErrC(rr, 404, "audio_not_found", "音频文件不存在：a.flac", map[string]any{"name": "a.flac"})
	if rr.Code != 404 {
		t.Fatalf("status = %d, want 404", rr.Code)
	}
	var body map[string]any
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
	var body map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, ok := body["params"]; ok {
		t.Fatalf("params should be omitted: %#v", body)
	}
}

func TestWriteErrCOmitsEmptyTagEditParams(t *testing.T) {
	rr := httptest.NewRecorder()
	WriteErrC(rr, 400, "organize_tags_empty", "没有要写入的标签", app.TagEditFailParams{})
	var body map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if _, ok := body["params"]; ok {
		t.Fatalf("空 typed params 应省略：%#v", body)
	}
}

func TestWriteErrCFillsDetailCodeForTagEditParams(t *testing.T) {
	rr := httptest.NewRecorder()
	WriteErrC(rr, 500, "tags_saved_index_failed", "保存失败", app.TagEditFailParams{Name: "曲目", Detail: "磁盘已满"})
	var body map[string]any
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	params, ok := body["params"].(map[string]any)
	if !ok || params["name"] != "曲目" || params["detail"] != "磁盘已满" || params["detail_code"] != core.InternalDetailCode {
		t.Fatalf("params = %#v", body["params"])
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
	if p.DetailCode != "tagio_unsupported_field" {
		t.Fatalf("detail_code = %#v", p.DetailCode)
	}
	if p.Format != ".dsf" || p.Field != "lyrics" {
		t.Fatalf("format/field = %#v", p)
	}
	if p.Detail != "DSF 不支持写入歌词字段" {
		t.Fatalf("detail fallback = %#v", p.Detail)
	}
}

func TestCauseDetailCarriesDetailErrorCode(t *testing.T) {
	err := core.NewDetailError("lrc_write_io", errors.New("permission denied"), map[string]any{"path": "x.lrc"})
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
	params := map[string]any{"detail": "磁盘已满"}
	rr := httptest.NewRecorder()
	WriteErrC(rr, 500, "mark_save_failed", "标记保存失败：磁盘已满", params)
	var body map[string]any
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

// JSON 正文缓存保留多条并按 LRU 淘汰：/api/library 与 /api/tracks 交替请求时
// 不能互相踢掉对方；容量固定，不能随历史 revision 无限增长。
func TestJSONBodyCacheLRUAndBounded(t *testing.T) {
	c := newJSONBodyLRU(2)
	c.put("a", []byte("body-a"), "tag-a")
	c.put("b", []byte("body-b"), "tag-b")
	if body, tag, ok := c.get("a"); !ok || string(body) != "body-a" || tag != "tag-a" {
		t.Fatalf("应命中第一项：%q %q %v", body, tag, ok)
	}
	c.put("c", []byte("body-c"), "tag-c")
	if c.len() != 2 {
		t.Fatalf("缓存应保持有界，当前 %d 条", c.len())
	}
	if _, _, ok := c.get("b"); ok {
		t.Fatal("最久未使用的条目应被淘汰")
	}
	if _, _, ok := c.get("a"); !ok {
		t.Fatal("刚访问过的条目不应被淘汰")
	}
	if body, tag, ok := c.get("c"); !ok || string(body) != "body-c" || tag != "tag-c" {
		t.Fatalf("新条目应在缓存中：%q %q %v", body, tag, ok)
	}
}

func TestWriteJSONEncodeFailureHasStableCode(t *testing.T) {
	rr := httptest.NewRecorder()
	WriteJSON(rr, 200, map[string]any{"bad": func() {}})
	if rr.Code != 500 {
		t.Fatalf("status = %d, want 500", rr.Code)
	}
	var body map[string]any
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
