package cue

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

func TestParseFileRejectsOversizeCue(t *testing.T) {
	path := filepath.Join(t.TempDir(), "huge.cue")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(maxCueFileBytes + 1); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseFile(path); !errors.Is(err, core.ErrFileTooLarge) {
		t.Fatalf("超大 cue 应被拒绝，实际 %v", err)
	}
}
