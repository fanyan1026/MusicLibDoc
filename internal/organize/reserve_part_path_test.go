package organize

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReservePartAndBackupPathsFitNameLimit(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, strings.Repeat("长歌", 90)+".flac")
	part, err := reservePartPath(dst)
	if err != nil {
		t.Fatalf("reservePartPath: %v", err)
	}
	if base := filepath.Base(part); len(base) > 255 {
		t.Fatalf("中间态名字超过 255 字节：%d", len(base))
	}
	if filepath.Ext(part) != ".flac" {
		t.Fatalf("应保留扩展名：%q", part)
	}
	if _, err := os.Stat(part); !os.IsNotExist(err) {
		t.Fatalf("占位文件应已删除：%v", err)
	}

	bak, err := backupPath(dst)
	if err != nil {
		t.Fatalf("backupPath: %v", err)
	}
	if base := filepath.Base(bak); len(base) > 255 {
		t.Fatalf("备份名字超过 255 字节：%d", len(base))
	}
	if filepath.Ext(bak) != ".flac" {
		t.Fatalf("备份应保留扩展名：%q", bak)
	}
	if _, err := os.Stat(bak); !os.IsNotExist(err) {
		t.Fatalf("备份占位文件应已删除：%v", err)
	}
}
