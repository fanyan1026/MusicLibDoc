package tagio

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	mltag "github.com/hanxi/tag"
)

func TestReadAndValidateRecoverFromTagLibraryPanic(t *testing.T) {
	old := readTagFile
	t.Cleanup(func() { readTagFile = old })
	readTagFile = func(io.ReadSeeker) (mltag.Metadata, error) {
		panic("boom in tag library")
	}
	path := filepath.Join(t.TempDir(), "x.mp3")
	if err := os.WriteFile(path, []byte("not-a-real-mp3"), 0o600); err != nil {
		t.Fatal(err)
	}
	meta, err := Read(path)
	if err == nil || meta != nil || !strings.Contains(err.Error(), "boom in tag library") {
		t.Fatalf("Read panic should become ordinary error, meta=%v err=%v", meta, err)
	}
	err = Validate(path)
	if err == nil || !strings.Contains(err.Error(), "boom in tag library") {
		t.Fatalf("Validate panic should become ordinary error, err=%v", err)
	}
	// 库返回普通错误时保持原样返回，不被 recover 改写。
	readTagFile = func(io.ReadSeeker) (mltag.Metadata, error) {
		return nil, errors.New("parse failed")
	}
	if _, err := Read(path); err == nil || err.Error() != "parse failed" {
		t.Fatalf("ordinary error should pass through, got %v", err)
	}
}
