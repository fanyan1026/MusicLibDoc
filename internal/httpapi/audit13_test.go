package httpapi

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGatewayLocationWriter(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &gatewayLocationWriter{ResponseWriter: rec, prefix: "/app/music"}
	w.Header().Set("Location", "/login")
	if _, err := w.Write([]byte("hi")); err != nil {
		t.Fatal(err)
	}
	if loc := rec.Header().Get("Location"); loc != "/app/music/login" {
		t.Fatalf("隐式 200 时未补前缀：%q", loc)
	}
	// 幂等：再写一次不会叠加前缀。
	if _, err := w.Write([]byte("hi")); err != nil {
		t.Fatal(err)
	}
	if loc := rec.Header().Get("Location"); loc != "/app/music/login" {
		t.Fatalf("前缀被叠加：%q", loc)
	}

	// ReadFrom 走 io.Copy 兜底（ResponseRecorder 不实现 ReaderFrom）。
	n, err := w.ReadFrom(strings.NewReader("abcdef"))
	if err != nil || n != 6 {
		t.Fatalf("ReadFrom n=%d err=%v", n, err)
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte("abcdef")) {
		t.Fatalf("ReadFrom 内容未写入：%q", rec.Body.String())
	}

	w.Flush()
	if !rec.Flushed {
		t.Fatal("Flush 未透传到下层")
	}
}
