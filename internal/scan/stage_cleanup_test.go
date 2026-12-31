package scan

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestIterFilesCleansStaleStageCopies(t *testing.T) {
	dir := t.TempDir()
	// 留底名必须是 .原名.mltx-<12 位十六进制>；只是名字里含 .mltx- 的
	// 普通隐藏文件（.mltx-notes）不在清理范围内。
	old := filepath.Join(dir, ".song.lrc.mltx-0123456789ab")
	inFlight := filepath.Join(dir, ".song2.lrc.mltx-cdef01234567")
	notes := filepath.Join(dir, ".mltx-notes")
	for _, p := range []string{old, inFlight, notes} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-7 * time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	inFlightTime := time.Now().Add(-5 * time.Hour)
	if err := os.Chtimes(inFlight, inFlightTime, inFlightTime); err != nil {
		t.Fatal(err)
	}
	if _, _, err := iterFiles(dir, true, map[string]bool{}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("超过 TxSweepMaxAge 的留底应被清掉: %v", err)
	}
	if _, err := os.Stat(inFlight); err != nil {
		t.Fatalf("仍在 6 小时事务窗口内的留底不能删: %v", err)
	}
	if err := os.Chtimes(notes, past, past); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(notes); err != nil {
		t.Fatalf("非留底的同前缀隐藏文件不能删: %v", err)
	}
}
