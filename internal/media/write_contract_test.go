package media

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/tagio"
)

func TestWrapWriteErrorKeepsPrecheckKindsAndReclassifiesReadback(t *testing.T) {
	// 预检阶段的明确语义必须原样保留，调用方才能据此决定 UI 提示。
	fieldErr := &tagio.Error{Kind: tagio.KindUnsupportedField, Op: "write", Format: ".dff", Field: "album"}
	if got := wrapWriteError(fieldErr, ".dff"); got != fieldErr {
		t.Fatalf("预检字段错误应原样透传：%v", got)
	}
	// 提交前回读失败来自 ReadAudio，但对写入调用方仍是 write_failed。
	readback := &tagio.Error{Kind: tagio.KindReadFailed, Op: "read", Format: ".mp3", Message: "回读失败"}
	wrapped := wrapWriteError(readback, ".mp3")
	e := tagio.AsError(wrapped)
	if e == nil || e.Kind != tagio.KindWriteFailed || e.Format != ".mp3" {
		t.Fatalf("回读失败应归为 write_failed：%+v", e)
	}
	if !errors.Is(wrapped, readback) {
		t.Fatal("重新分类后应保留原始错误链")
	}
	// I/O 与部分写入是更低层的事实，不能再被笼统改写成 write_failed。
	for _, kind := range []tagio.ErrorKind{tagio.KindIO, tagio.KindPartial} {
		typed := &tagio.Error{Kind: kind, Op: "write", Format: ".flac", Message: "底层失败"}
		if got := wrapWriteError(typed, ".flac"); got != typed {
			t.Fatalf("%s 应原样透传：%v", kind, got)
		}
	}
	plain := errors.New("permission denied")
	if e := tagio.AsError(wrapWriteError(plain, ".flac")); e == nil || e.Kind != tagio.KindWriteFailed {
		t.Fatalf("普通写入错误应归为 write_failed：%+v", e)
	}
}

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
