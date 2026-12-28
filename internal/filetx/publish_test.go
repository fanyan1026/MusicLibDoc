package filetx

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestPublishNoReplaceSuccessAndExisting(t *testing.T) {
	dir := t.TempDir()
	part := filepath.Join(dir, ".mldpart.lrc")
	dst := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(part, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := PublishNoReplace(part, dst); err != nil {
		t.Fatalf("发布失败：%v", err)
	}
	if _, err := os.Stat(part); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("成功后应移走中间文件：%v", err)
	}
	part2 := filepath.Join(dir, ".mldpart2.lrc")
	if err := os.WriteFile(part2, []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := PublishNoReplace(part2, dst); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("已有目标应返回 ErrExist：%v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "new" {
		t.Fatalf("已有目标被覆盖：%q", got)
	}
}

func TestPublishNoReplaceMissingPart(t *testing.T) {
	dir := t.TempDir()
	if err := PublishNoReplace(filepath.Join(dir, "missing.lrc"), filepath.Join(dir, "dst.lrc")); err == nil {
		t.Fatal("中间文件不存在应报错")
	}
}

func TestCopyPublishNoReplaceDirect(t *testing.T) {
	dir := t.TempDir()
	part := filepath.Join(dir, "part.lrc")
	dst := filepath.Join(dir, "out.lrc")
	if err := os.WriteFile(part, []byte("copy-body"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := copyPublishNoReplace(part, dst); err != nil {
		t.Fatalf("回退复制发布失败：%v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "copy-body" {
		t.Fatalf("回退发布内容不对：%q", got)
	}
	// 目标存在时应返回 ErrExist，不覆盖已有文件。
	if err := copyPublishNoReplace(part, dst); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("目标已存在应返回 ErrExist：%v", err)
	}
}
