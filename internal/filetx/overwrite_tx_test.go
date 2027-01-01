package filetx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOverwriteBackupNameFitsLimit(t *testing.T) {
	dir := t.TempDir()
	// 直接验证备份名预算：这个长度在 Windows NTFS 合法，但 UTF-8 字节数超过
	// Linux 单文件名上限，不能先落盘创建原文件，否则用例在 Linux 上会先失败。
	dst := filepath.Join(dir, strings.Repeat("长歌", 90)+".flac")
	bak, err := overwriteBackupPath(dst)
	if err != nil {
		t.Fatalf("overwriteBackupPath: %v", err)
	}
	if base := filepath.Base(bak); len(base) > 255 {
		t.Fatalf("备份名字超过 255 字节：%d", len(base))
	}
	if filepath.Ext(bak) != ".flac" {
		t.Fatalf("备份应保留扩展名：%q", bak)
	}
}

func TestPrepareOverwriteRestoresBackup(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "song.flac")
	if err := os.WriteFile(dst, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	tx, err := PrepareOverwrite(dst)
	if err != nil {
		t.Fatalf("PrepareOverwrite: %v", err)
	}
	bak := tx.Backup()
	if filepath.Ext(bak) != ".flac" {
		t.Fatalf("备份应保留扩展名：%q", bak)
	}
	if got, err := os.ReadFile(bak); err != nil || string(got) != "old" {
		t.Fatalf("备份内容应为旧文件：content=%q err=%v", got, err)
	}
	if err := tx.RestoreBackup(nil); err != nil {
		t.Fatalf("RestoreBackup: %v", err)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "old" {
		t.Fatalf("还原后原目标应存在：content=%q err=%v", got, err)
	}
	if _, err := os.Stat(bak); !os.IsNotExist(err) {
		t.Fatalf("还原后备份不应存在：%v", err)
	}
}
