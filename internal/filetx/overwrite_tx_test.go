package filetx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrepareOverwriteBackupNameFitsLimit(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, strings.Repeat("长歌", 90)+".flac")
	if err := os.WriteFile(dst, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	tx, err := PrepareOverwrite(dst)
	if err != nil {
		t.Fatalf("PrepareOverwrite: %v", err)
	}
	bak := tx.Backup()
	if base := filepath.Base(bak); len(base) > 255 {
		t.Fatalf("备份名字超过 255 字节：%d", len(base))
	}
	if filepath.Ext(bak) != ".flac" {
		t.Fatalf("备份应保留扩展名：%q", bak)
	}
	if err := tx.RestoreBackup(nil); err != nil {
		t.Fatalf("RestoreBackup: %v", err)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("还原后原目标应存在：%v", err)
	}
	if _, err := os.Stat(bak); !os.IsNotExist(err) {
		t.Fatalf("还原后备份不应存在：%v", err)
	}
}
