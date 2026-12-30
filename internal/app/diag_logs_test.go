package app

import (
	"bytes"
	"os"
	"path/filepath"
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

func TestWriteCSVRowOutput(t *testing.T) {
	var b bytes.Buffer
	writeCSVRow(&b, []string{"普通", "a,b", `a"b`})
	if got, want := b.String(), "\"普通\",\"a,b\",\"a\"\"b\"\n"; got != want {
		t.Fatalf("writeCSVRow=%q，期望 %q", got, want)
	}
}

func writeTailTemp(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "MusicLibDoc.log")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReadTailKeepsWholeFileWhenShorterThanWindow(t *testing.T) {
	p := writeTailTemp(t, "a\nb\nc")
	got, err := readTail(p, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "a\nb\nc" {
		t.Fatalf("readTail=%q", got)
	}
}

func TestReadTailDropsPartialFirstLine(t *testing.T) {
	p := writeTailTemp(t, "0123456789\nsecond\nthird\n")
	// 12 字节窗口从第二行中间开始，残破首行必须丢掉。
	got, err := readTail(p, 12)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "third\n" {
		t.Fatalf("readTail=%q，期望只剩完整行", got)
	}
}

func TestReadTailKeepsLineWhenWindowStartsAtLineBoundary(t *testing.T) {
	p := writeTailTemp(t, "0123456789\nsecond\nthird\n")
	// 13 字节窗口正好从第二行行首开始，不能把完整行当残行丢掉。
	got, err := readTail(p, 13)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "second\nthird\n" {
		t.Fatalf("readTail=%q，期望保留完整两行", got)
	}
}

func TestReadTailExactWindowAndMissingFile(t *testing.T) {
	p := writeTailTemp(t, "abcdef")
	got, err := readTail(p, 6)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "abcdef" {
		t.Fatalf("readTail=%q", got)
	}
	if _, err := readTail(filepath.Join(t.TempDir(), "missing.log"), 8); err == nil {
		t.Fatal("缺失文件应返回错误")
	}
}

func TestTailTextLimitsLinesAndKeepsTrailingNewline(t *testing.T) {
	p := writeTailTemp(t, "1\n2\n3\n4\n5\n")
	if got := tailText(p, 1024, 2); got != "4\n5\n" {
		t.Fatalf("tailText=%q", got)
	}
	if got := tailText(p, 1024, 0); got != "1\n2\n3\n4\n5\n" {
		t.Fatalf("maxLines=0 不应截断：%q", got)
	}
	if got := tailText(p, 1024, 1); got != "5\n" {
		t.Fatalf("tailText=%q", got)
	}
	if got := tailText(filepath.Join(t.TempDir(), "missing.log"), 8, 2); got != "" {
		t.Fatalf("缺失文件应返回空串：%q", got)
	}
}
