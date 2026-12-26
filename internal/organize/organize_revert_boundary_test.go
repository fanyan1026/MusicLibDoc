package organize

import (
	"os"
	"path/filepath"
	"testing"
)

// 撤销时账本里的 Dst 会被当作源读取并删除；账本被污染后不能把库外路径搬进库内。
func TestRevertItemRejectsTargetOutsideAllowedDirs(t *testing.T) {
	root := t.TempDir()
	inbox := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.flac")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(inbox, "secret.flac")

	err := RevertItem(src, outside, root, []string{root, inbox}, int64(len("secret")), 0)
	if err == nil {
		t.Fatal("库外账本目标路径应拒绝撤销")
	}
	if _, statErr := os.Stat(outside); statErr != nil {
		t.Fatalf("库外文件不应被移动或删除：%v", statErr)
	}
	if _, statErr := os.Stat(src); !os.IsNotExist(statErr) {
		t.Fatalf("库外文件不应被复制进待整理目录：%v", statErr)
	}
}

func TestRevertItemRejectsSymlinkTargetOutside(t *testing.T) {
	root := t.TempDir()
	inbox := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.flac")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link.flac")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	src := filepath.Join(inbox, "link.flac")
	if err := RevertItem(src, link, root, []string{root, inbox}, int64(len("secret")), 0); err == nil {
		t.Fatal("指向库外的软链目标应拒绝撤销")
	}
	if _, statErr := os.Stat(outside); statErr != nil {
		t.Fatalf("库外目标不应被删除：%v", statErr)
	}
}

func TestRevertItemRestoresTargetInsideAllowedDirs(t *testing.T) {
	root := t.TempDir()
	inbox := t.TempDir()
	src := filepath.Join(inbox, "歌.wav")
	dst := filepath.Join(root, "专辑", "歌.wav")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := makeWAV(dst, 1); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if err := RevertItem(src, dst, root, []string{root, inbox}, st.Size(), 0); err != nil {
		t.Fatalf("合法的撤销不应被边界检查拒绝：%v", err)
	}
	got, err := os.ReadFile(src)
	if err != nil || len(got) != int(st.Size()) {
		t.Fatalf("文件应退回原目录：%d 字节 err=%v", len(got), err)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("撤销后库内原目标应消失：%v", err)
	}
}
