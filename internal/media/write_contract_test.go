package media

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/tagio"
)

func TestWriteContractUnsupportedDFFFieldIsTypedAndAtomic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "song.dff")
	if err := os.WriteFile(path, minimalDFF(), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	err = WriteAudioTagsWithCover(path, map[string]string{"album": "不支持"}, nil, nil, false)
	e := tagio.AsError(err)
	if e == nil {
		t.Fatalf("应返回契约错误，实际 %v", err)
	}
	if e.Kind != tagio.KindUnsupportedField || e.Format != ".dff" || e.Field != "album" {
		t.Fatalf("错误分类不符：%+v", e)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("不支持字段写入失败后原文件被修改")
	}
}

func TestWriteContractInvalidYearIsTypedAndAtomic(t *testing.T) {
	path := filepath.Join(t.TempDir(), "song.mp3")
	if err := os.WriteFile(path, mp3Fixture, 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	err = WriteAudioTags(path, map[string]string{"year": "not-a-year"}, nil, false)
	e := tagio.AsError(err)
	if e == nil {
		t.Fatalf("应返回契约错误，实际 %v", err)
	}
	if e.Kind != tagio.KindInvalidValue || e.Format != ".mp3" || e.Field != "year" {
		t.Fatalf("错误分类不符：%+v", e)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("非法年份失败后原文件被修改")
	}
}

func TestWriteAndReadUnsupportedFormatAreTyped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "song.txt")
	if err := os.WriteFile(path, []byte("not audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteAudioTags(path, map[string]string{"title": "x"}, nil, false); tagio.KindOf(err) != tagio.KindUnsupportedFormat {
		t.Fatalf("写入未知格式应返回 unsupported_format，实际 %v（kind=%q）", err, tagio.KindOf(err))
	}
	if _, err := ReadAudio(path); tagio.KindOf(err) != tagio.KindUnsupportedFormat {
		t.Fatalf("读取未知格式应返回 unsupported_format，实际 %v（kind=%q）", err, tagio.KindOf(err))
	}
}
