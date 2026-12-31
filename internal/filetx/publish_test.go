package filetx

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestPublishNoReplaceSuccessAndExisting(t *testing.T) {
	dir := t.TempDir()
	part := filepath.Join(dir, ".mldpart.lrc")
	dst := filepath.Join(dir, "song.lrc")
	if err := os.WriteFile(part, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := PublishNoReplace(part, dst); err != nil {
		t.Fatalf("发布失败：%v", err)
	}
	if _, err := os.Stat(part); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("成功后应移走中间文件：%v", err)
	}
	part2 := filepath.Join(dir, ".mldpart2.lrc")
	if err := os.WriteFile(part2, []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := PublishNoReplace(part2, dst); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("已有目标应返回 ErrExist：%v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "new" {
		t.Fatalf("已有目标被覆盖：%q", got)
	}
}

func TestPublishNoReplaceUsesRenameWithoutCopyWhenLinkUnsupported(t *testing.T) {
	dir := t.TempDir()
	part := filepath.Join(dir, "part.flac")
	dst := filepath.Join(dir, "song.flac")
	if err := os.WriteFile(part, []byte("audio-body"), 0o644); err != nil {
		t.Fatal(err)
	}
	copyCalled := false
	swapOps(t, func(o *ops) {
		o.link = func(string, string) error { return errors.New("hardlink unsupported") }
		o.copy = func(io.Writer, io.Reader) (int64, error) {
			copyCalled = true
			return 0, errors.New("unexpected copy")
		}
	})
	if err := PublishNoReplace(part, dst); err != nil {
		t.Fatalf("无硬链接时应直接改名发布：%v", err)
	}
	if copyCalled {
		t.Fatal("无硬链接但可 rename 时不应复制整份文件")
	}
	if got, _ := os.ReadFile(dst); string(got) != "audio-body" {
		t.Fatalf("目标内容不对：%q", got)
	}
	if _, err := os.Stat(part); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("改名发布后 part 应消失：%v", err)
	}
}

func TestPublishNoReplaceRenameExistingKeepsPart(t *testing.T) {
	dir := t.TempDir()
	part := filepath.Join(dir, "part.flac")
	dst := filepath.Join(dir, "song.flac")
	if err := os.WriteFile(part, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	swapOps(t, func(o *ops) {
		o.link = func(string, string) error { return errors.New("hardlink unsupported") }
		o.renameNoReplace = func(string, string) error { return fs.ErrExist }
	})
	if err := PublishNoReplace(part, dst); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("rename 发现目标已存在应返回 ErrExist：%v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "old" {
		t.Fatalf("已有目标被覆盖：%q", got)
	}
	if _, err := os.Stat(part); err != nil {
		t.Fatalf("发布失败时 part 应保留：%v", err)
	}
}

func TestPublishNoReplaceFallsBackToCopyWhenRenameUnavailable(t *testing.T) {
	dir := t.TempDir()
	part := filepath.Join(dir, "part.flac")
	dst := filepath.Join(dir, "song.flac")
	if err := os.WriteFile(part, []byte("copy-fallback"), 0o644); err != nil {
		t.Fatal(err)
	}
	origRename := fileOps.renameNoReplace
	renameCalls, copyCalled := 0, false
	swapOps(t, func(o *ops) {
		o.link = func(string, string) error { return errors.New("hardlink unsupported") }
		o.copy = func(w io.Writer, r io.Reader) (int64, error) {
			copyCalled = true
			return io.Copy(w, r)
		}
		o.renameNoReplace = func(src, target string) error {
			renameCalls++
			if renameCalls == 1 {
				return errors.New("cross-device rename unsupported")
			}
			return origRename(src, target)
		}
	})
	if err := PublishNoReplace(part, dst); err != nil {
		t.Fatalf("rename 不可用时应回退复制发布：%v", err)
	}
	if !copyCalled {
		t.Fatal("rename 不可用时应走复制回退")
	}
	if got, _ := os.ReadFile(dst); string(got) != "copy-fallback" {
		t.Fatalf("回退发布内容不对：%q", got)
	}
	if _, err := os.Stat(part); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("回退发布成功后 part 应消失：%v", err)
	}
}

func TestPublishNoReplaceMissingPart(t *testing.T) {
	dir := t.TempDir()
	if err := PublishNoReplace(filepath.Join(dir, "missing.lrc"), filepath.Join(dir, "dst.lrc")); err == nil {
		t.Fatal("中间文件不存在应报错")
	}
}

func TestCopyPublishNoReplaceDirect(t *testing.T) {
	dir := t.TempDir()
	part := filepath.Join(dir, "part.lrc")
	dst := filepath.Join(dir, "out.lrc")
	if err := os.WriteFile(part, []byte("copy-body"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := copyPublishNoReplace(part, dst); err != nil {
		t.Fatalf("回退复制发布失败：%v", err)
	}
	if got, _ := os.ReadFile(dst); string(got) != "copy-body" {
		t.Fatalf("回退发布内容不对：%q", got)
	}
	// 目标存在时应返回 ErrExist，不覆盖已有文件。
	if err := copyPublishNoReplace(part, dst); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("目标已存在应返回 ErrExist：%v", err)
	}
}
