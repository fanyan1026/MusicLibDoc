package fix

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteTextVerifiedPreservesCRLF(t *testing.T) {
	dir := t.TempDir()
	lrc := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(lrc, []byte("[00:01.00]旧一\r\n[00:02.00]旧二\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteTextVerified(lrc, "[00:01.00]新一\n[00:02.00]新二"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(lrc)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "\r\n") || strings.Contains(string(raw), "\n\n") {
		t.Fatalf("应保留 CRLF: %q", raw)
	}
	if !strings.Contains(string(raw), "新一") {
		t.Fatalf("新内容未写入: %q", raw)
	}
	// 校验通过后不应留下写入窗口内的留底文件。
	if left, _ := filepath.Glob(filepath.Join(dir, ".*.mltx-*")); len(left) != 0 {
		t.Fatalf("不应残留留底文件: %v", left)
	}
}

func TestReadLrcTextAndWriteFailure(t *testing.T) {
	dir := t.TempDir()
	lrc := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(lrc, []byte("[00:01.00]第一句\n[00:02.00]第二句"), 0o644); err != nil {
		t.Fatal(err)
	}
	text, enc, err := ReadLrcText(lrc)
	if err != nil || !strings.Contains(text, "第一句") || enc == "" {
		t.Fatalf("读取失败: text=%q enc=%q err=%v", text, enc, err)
	}
	// 目录不可写时写入必须中止，原文件不能被覆盖。
	blocked := filepath.Join(dir, "blocked")
	if err := os.WriteFile(blocked, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteTextVerified(filepath.Join(blocked, "x.lrc"), "不应写入"); err == nil {
		t.Fatal("目录不可用应返回错误")
	}
	raw, _ := os.ReadFile(lrc)
	if !strings.Contains(string(raw), "第一句") {
		t.Fatalf("写入失败后原文件被改写: %q", raw)
	}
}
