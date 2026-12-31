package core

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestReadFileLimitRejectsOversize(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "lyric.lrc")
	if err := os.WriteFile(path, []byte("1234"), 0o600); err != nil {
		t.Fatal(err)
	}
	if raw, err := ReadFileLimit(path, 4); err != nil || string(raw) != "1234" {
		t.Fatalf("恰好达到上限应成功：raw=%q err=%v", raw, err)
	}
	if _, err := ReadFileLimit(path, 3); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("超限应返回 ErrFileTooLarge，实际 %v", err)
	}
	if _, err := ReadRaw(path); err != nil {
		t.Fatalf("普通大小文件 ReadRaw 应成功：%v", err)
	}
}

func TestReadRawRejectsHugeFileByStat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "huge.lrc")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(MaxLyricFileBytes + 1); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRaw(path); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("超大文件应在读取前被拒绝，实际 %v", err)
	}
}
