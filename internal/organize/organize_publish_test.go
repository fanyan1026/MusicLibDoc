package organize

// 不覆盖发布的守卫。
// 目标是：发布要么完整成立，要么完全不动——不能覆盖发布瞬间才出现的同名目标，
// 也不能在正式文件名下留下截断内容（旧实现用 O_EXCL 先占名再复制）。

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/atomicfs"
	"github.com/fanyan1026/MusicLibDoc/internal/filetx"
)

func TestPublishNoReplaceKeepsExistingTarget(t *testing.T) {
	dir := t.TempDir()
	part := filepath.Join(dir, ".mldpart-a.lrc")
	dst := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(part, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := filetx.PublishNoReplace(part, dst)
	if !errors.Is(err, fs.ErrExist) {
		t.Fatalf("目标已存在时必须返回 ErrExist，实际 %v", err)
	}
	got, _ := os.ReadFile(dst)
	if string(got) != "old" {
		t.Fatalf("已有目标内容被改动：%q", got)
	}
	if _, err := os.Stat(part); err != nil {
		t.Fatalf("发布失败时中间文件应保留给调用方清理：%v", err)
	}
	assertNoPublishTemp(t, dir)
}

func TestPublishNoReplacePublishesCompleteFile(t *testing.T) {
	dir := t.TempDir()
	part := filepath.Join(dir, ".mldpart-b.lrc")
	dst := filepath.Join(dir, "song.lrc")
	body := strings.Repeat("歌词行\n", 4096)
	if err := os.WriteFile(part, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := filetx.PublishNoReplace(part, dst); err != nil {
		t.Fatalf("发布失败：%v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("目标不存在：%v", err)
	}
	if string(got) != body {
		t.Fatalf("目标内容不完整：%d 字节，期望 %d", len(got), len(body))
	}
	if _, err := os.Stat(part); !os.IsNotExist(err) {
		t.Fatalf("发布成功后中间文件应删除：%v", err)
	}
	assertNoPublishTemp(t, dir)
}

// assertNoPublishTemp 保证过程中不残留 .mldpublish-* 临时文件。
func assertNoPublishTemp(t *testing.T, dir string) {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".mldpublish-") {
			t.Fatalf("残留发布临时文件：%s", e.Name())
		}
	}
}

// TestRenameNoReplaceKeepsExistingTarget 守住最后一道发布兜底：没有硬链接的文件
// 系统上，改名必须是「目标不存在才成功」，不能像 os.Rename 那样直接覆盖。
func TestRenameNoReplaceKeepsExistingTarget(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		t.Skip("该平台没有 no-replace 改名原语，atomicfs.RenameNoReplace 会直接报错关闭")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src.lrc")
	dst := filepath.Join(dir, "dst.lrc")
	if err := os.WriteFile(src, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := atomicfs.RenameNoReplace(src, dst); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("目标已存在时必须返回 ErrExist，实际 %v", err)
	}
	if b, _ := os.ReadFile(dst); string(b) != "old" {
		t.Fatalf("目标被覆盖：%q", b)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("改名失败时源文件不能消失：%v", err)
	}
	// 目标不存在时正常改名。
	free := filepath.Join(dir, "free.lrc")
	if err := atomicfs.RenameNoReplace(src, free); err != nil {
		t.Fatalf("目标不存在时应改名成功：%v", err)
	}
	if b, _ := os.ReadFile(free); string(b) != "new" {
		t.Fatalf("改名后内容不对：%q", b)
	}
}
