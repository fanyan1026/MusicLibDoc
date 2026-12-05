package scan

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestIterFilesCleansStaleStageCopies(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, ".song.lrc.mltx-abc123")
	fresh := filepath.Join(dir, ".song2.lrc.mltx-def456")
	for _, p := range []string{old, fresh} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	if _, _, err := iterFiles(dir, true, map[string]bool{}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("超过 1 小时的留底应被清掉: %v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("刚写入的留底不能删: %v", err)
	}
}
