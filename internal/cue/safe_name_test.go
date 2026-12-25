package cue

// 文件名与通知长度都按「字节」而不是「字符」卡上限：
// 文件系统与平台接口的限额都是字节，按 rune 数算中文会超。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 去掉尾部点号或截断后，不能留下会被 SMB/Windows 静默裁掉的尾随空格/点号。
func TestSafeNameTrimsTrailingSpaceAndDots(t *testing.T) {
	if got := safeName("歌名 ."); got != "歌名" {
		t.Fatalf("safeName(%q)=%q，期望 歌名", "歌名 .", got)
	}
	long := strings.Repeat("a", safeNameMaxBytes) + " .x"
	if got := safeName(long); strings.HasSuffix(got, " ") || strings.HasSuffix(got, ".") {
		t.Fatalf("截断后仍带尾随空格/点号：%q", got)
	}
}

func TestSafeNameByteBounded(t *testing.T) {
	long := strings.Repeat("超长的中文歌名", 40) // 7 × 40 = 280 个汉字 = 840 字节
	got := safeName(long)
	if len(got) > safeNameMaxBytes {
		t.Fatalf("文件名 %d 字节，超过上限 %d", len(got), safeNameMaxBytes)
	}
	if strings.ContainsRune(got, '\uFFFD') {
		t.Fatalf("截断切在 rune 中间，出现替换字符：%q", got)
	}
}

// 截断后仍能真的落盘：给足前缀与扩展名后总长度不超过 255 字节。
func TestSafeNameFitsFilesystem(t *testing.T) {
	dir := t.TempDir()
	name := "01 - " + safeName(strings.Repeat("很长的专辑名与歌名", 30)) + ".flac"
	if len(name) > 255 {
		t.Fatalf("落盘文件名 %d 字节，会 ENAMETOOLONG", len(name))
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
		t.Fatalf("落盘失败：%v", err)
	}
}
