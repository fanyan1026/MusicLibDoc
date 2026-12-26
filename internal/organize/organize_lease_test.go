package organize

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// 手动写入槽位在长文件复制期间被心跳回收后，执行必须中止并清理半成品：
// 不能发布目标、不能留下 .mldtmp 中间文件，也不能删除源文件。
func TestExecuteItemAbortsWhenLeaseExpiresDuringCopy(t *testing.T) {
	root := t.TempDir()
	inbox := t.TempDir()
	src := filepath.Join(inbox, "big.flac")
	data := make([]byte, 512<<10)
	for i := range data {
		data[i] = byte(i)
	}
	if err := os.WriteFile(src, data, 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(root, "专辑", "big.flac")
	calls := 0
	out := ExecuteItem(Item{Src: src, Dst: dst, DstDir: filepath.Dir(dst), DstName: filepath.Base(dst)},
		ExecOptions{Root: root, Alive: func() bool {
			calls++
			return calls <= 2
		}})
	if out.Status != ExecFailed {
		t.Fatalf("租约失效应返回 failed，实际 %s（%s）", out.Status, out.Note)
	}
	found := false
	for _, n := range out.Notes {
		if n.Code == "manual_write_lease_expired" {
			found = true
		}
	}
	if !found {
		t.Fatalf("应返回 manual_write_lease_expired 说明，实际 %+v", out.Notes)
	}
	if _, err := os.Stat(dst); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("租约失效后不得发布目标文件：%v", err)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("源文件必须保留：%v", err)
	}
	matches, _ := filepath.Glob(filepath.Join(filepath.Dir(dst), ".*.mldtmp*"))
	if len(matches) != 0 {
		parts, _ := filepath.Glob(filepath.Join(filepath.Dir(dst), "*.mldtmp*"))
		t.Fatalf("不得留下中间文件：%v %v", matches, parts)
	}
}

// 账本里的 src 若被替换为指向库内 dst 的软链，src 与 dst 是同一文件；
// 撤销不能因此删掉 dst 只留下悬空软链。
func TestRevertItemRejectsSymlinkSrcPointingToDst(t *testing.T) {
	root := t.TempDir()
	inbox := t.TempDir()
	dst := filepath.Join(root, "专辑", "歌.wav")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := makeWAV(dst, 1); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(inbox, "歌.wav")
	if err := os.Symlink(dst, src); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	st, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	err = RevertItem(src, dst, root, []string{root, inbox}, st.Size(), 0)
	if err == nil {
		t.Fatal("指向库内 dst 的软链源文件应被拒绝撤销")
	}
	if _, statErr := os.Stat(dst); statErr != nil {
		t.Fatalf("库内 dst 必须保留：%v", statErr)
	}
	if li, lerr := os.Lstat(src); lerr != nil || li.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("软链源应原样保留：info=%v err=%v", li, lerr)
	}
}
