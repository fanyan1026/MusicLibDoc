package httpapi

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCSVCellFormulaPrefix(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"=1+1", "\"'=1+1\""},
		{"＝1+1", "\"'＝1+1\""},
		{"－1", "\"'－1\""},
		{"+1", "\"'+1\""},
		{"@sum", "\"'@sum\""},
		{"中文名", "\"中文名\""},
		{"", "\"\""},
	}
	for _, c := range cases {
		if got := csvCell(c.in); got != c.want {
			t.Fatalf("csvCell(%q)=%s，期望 %s", c.in, got, c.want)
		}
	}
}

func TestWriteCSVRowDoesNotMutateCaller(t *testing.T) {
	fields := []string{"=x", `a"b`}
	var b bytes.Buffer
	writeCSVRow(&b, fields)
	if got, want := b.String(), "\"'=x\",\"a\"\"b\"\n"; got != want {
		t.Fatalf("writeCSVRow=%q，期望 %q", got, want)
	}
	if fields[0] != "=x" || fields[1] != `a"b` {
		t.Fatalf("调用方切片被改写：%#v", fields)
	}
}

// 包装器要在 Write 与 WriteHeader 上都补前缀，并透传 Flush / ReadFrom。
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
