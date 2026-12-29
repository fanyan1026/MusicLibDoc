package httpkit

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHandleWritesJSONResponseAndHeaders(t *testing.T) {
	h := Handle(func(r *http.Request) (Response, error) {
		return Response{
			Status: http.StatusCreated,
			Header: http.Header{"X-Trace": {"ok"}},
			Body:   map[string]string{"hello": "世界"},
		}, nil
	})
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusCreated {
		t.Fatalf("status=%d", rec.Code)
	}
	if got := rec.Header().Get("X-Trace"); got != "ok" {
		t.Fatalf("X-Trace=%q", got)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type=%q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control=%q", got)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["hello"] != "世界" {
		t.Fatalf("body=%s err=%v", rec.Body.String(), err)
	}
}

func TestHandleDefaultsStatusOK(t *testing.T) {
	h := Handle(func(r *http.Request) (Response, error) {
		return Response{Body: map[string]bool{"ok": true}}, nil
	})
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d", rec.Code)
	}
}

func TestHandleWritesStructuredErrorWithHeader(t *testing.T) {
	h := Handle(func(r *http.Request) (Response, error) {
		return Response{}, NewHandlerError(http.StatusMethodNotAllowed, "probe_requires_post", "只接受 POST", nil).
			WithHeader("Allow", http.MethodPost)
	})
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status=%d", rec.Code)
	}
	if got := rec.Header().Get("Allow"); got != http.MethodPost {
		t.Fatalf("Allow=%q", got)
	}
	var body ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if body.OK || body.Code != "probe_requires_post" || body.Message != "只接受 POST" {
		t.Fatalf("响应体=%+v", body)
	}
}

func TestHandleUnknownErrorFallsBackToInternalError(t *testing.T) {
	h := Handle(func(r *http.Request) (Response, error) {
		return Response{}, errors.New("boom")
	})
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status=%d", rec.Code)
	}
	var body ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应失败: %v", err)
	}
	if body.OK || body.Code != "internal_error" || body.Message != "boom" {
		t.Fatalf("响应体=%+v", body)
	}
}

func TestHandleErrAbortedWritesNoResponse(t *testing.T) {
	h := Handle(func(r *http.Request) (Response, error) {
		return Response{}, ErrAborted
	})
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Body.Len() != 0 || rec.Header().Get("Content-Type") != "" {
		t.Fatalf("abort 不应写响应：header=%v body=%q", rec.Header(), rec.Body.String())
	}
}

func TestHandleWritesCacheableJSONResponse(t *testing.T) {
	h := Handle(func(r *http.Request) (Response, error) {
		return Response{Body: map[string]bool{"ok": true}, CacheKey: NewCacheKey("handler-cache-test", "1")}, nil
	})
	first := httptest.NewRecorder()
	h(first, httptest.NewRequest(http.MethodGet, "/api/test", nil))
	tag := first.Result().Header.Get("ETag")
	if first.Code != http.StatusOK || tag == "" {
		t.Fatalf("首次响应应带 ETag：status=%d tag=%q", first.Code, tag)
	}
	if cc := first.Result().Header.Get("Cache-Control"); cc != cachePrivateNoCache {
		t.Fatalf("Cache-Control=%q", cc)
	}
	second := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/test", nil)
	req.Header.Set("If-None-Match", tag)
	h(second, req)
	if second.Code != http.StatusNotModified || second.Body.Len() != 0 {
		t.Fatalf("条件命中应返回空正文 304：status=%d body=%q", second.Code, second.Body.String())
	}
}
