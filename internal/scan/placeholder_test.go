package scan

import (
	"os"
	"path/filepath"
	"testing"
)

// 占位歌词写入必须“写完读回一致”，并且不再依赖硬链接（exFAT/SMB 上也能建）。
func TestWritePlaceholderLrc(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "纯音乐.lrc")
	text := "[ti:纯音乐]\n[ar:某艺人]\n[00:00.00]此曲为纯音乐，请欣赏\n"
	if err := writePlaceholderLrc(target, text); err != nil {
		t.Fatalf("写占位歌词失败: %v", err)
	}
	got, err := os.ReadFile(target) // #nosec G304 -- 测试临时文件
	if err != nil {
		t.Fatalf("读回失败: %v", err)
	}
	if string(got) != text {
		t.Fatalf("内容不一致，实际 %q", string(got))
	}
}

// 写入失败要把错误返回给调用方（不再静默），且不留下半成品。
func TestWritePlaceholderLrcFailureSurfaces(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "不存在的目录", "x.lrc")
	err := writePlaceholderLrc(target, "hello")
	if err == nil {
		t.Fatal("目录不存在时应返回错误，不能静默成功")
	}
	if _, statErr := os.Stat(target); !os.IsNotExist(statErr) {
		t.Fatalf("失败后不应留下半成品: %v", statErr)
	}
}
