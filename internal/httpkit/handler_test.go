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
