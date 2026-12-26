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

// 租约在主文件提交后失效：必须保留 placed 结论，跳过随行文件与删源，
// 不能把已经落位的文件改判 failed/unknown 导致账本漏记。
func TestExecuteItemSkipsSidecarsAndDeleteWhenLeaseExpiresAfterCommit(t *testing.T) {
	root := t.TempDir()
	inbox := t.TempDir()
	src := filepath.Join(inbox, "歌.wav")
	if err := makeWAV(src, 1); err != nil {
		t.Fatal(err)
	}
	lyricSrc := filepath.Join(inbox, "歌.lrc")
	if err := os.WriteFile(lyricSrc, []byte("[00:00]测试歌词\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	coverSrc := filepath.Join(inbox, "cover.jpg")
	if err := os.WriteFile(coverSrc, []byte("cover"), 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(root, "专辑", "歌.wav")
	lyricDst, coverDst := SidecarTargets(dst, lyricSrc, coverSrc)
	out := ExecuteItem(Item{Src: src, Dst: dst, DstDir: filepath.Dir(dst), DstName: filepath.Base(dst), Lyric: lyricSrc, Cover: coverSrc},
		ExecOptions{Root: root, DeleteSource: true, Alive: func() bool {
			_, err := os.Stat(dst)
			return errors.Is(err, os.ErrNotExist)
		}})
	if out.Status != ExecPlaced {
		t.Fatalf("提交后租约失效仍应保持 placed，实际 %s（%s）", out.Status, out.Note)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("主文件应已落位：%v", err)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("源文件应保留：%v", err)
	}
	if _, err := os.Stat(lyricSrc); err != nil {
		t.Fatalf("源歌词应保留：%v", err)
	}
	if len(out.Sidecars) != 0 {
		t.Fatalf("租约失效后不应复制随行文件：%v", out.Sidecars)
	}
	for _, p := range []string{lyricDst, coverDst} {
		if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("随行文件目标不应出现：%s err=%v", p, err)
		}
	}
	if !hasLeaseExpiredNote(out.Notes) {
		t.Fatalf("应记录租约失效说明，实际 %+v", out.Notes)
	}
}

// 随行文件复制一半时租约失效：已复制的歌词保留，后续封面与删源停止。
func TestExecuteItemStopsSidecarsWhenLeaseExpiresMidway(t *testing.T) {
	root := t.TempDir()
	inbox := t.TempDir()
	src := filepath.Join(inbox, "歌.wav")
	if err := makeWAV(src, 1); err != nil {
		t.Fatal(err)
	}
	lyricSrc := filepath.Join(inbox, "歌.lrc")
	if err := os.WriteFile(lyricSrc, []byte("[00:00]测试歌词\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	coverSrc := filepath.Join(inbox, "cover.jpg")
	if err := os.WriteFile(coverSrc, []byte("cover"), 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(root, "专辑", "歌.wav")
	lyricDst, coverDst := SidecarTargets(dst, lyricSrc, coverSrc)
	out := ExecuteItem(Item{Src: src, Dst: dst, DstDir: filepath.Dir(dst), DstName: filepath.Base(dst), Lyric: lyricSrc, Cover: coverSrc},
		ExecOptions{Root: root, DeleteSource: true, Alive: func() bool {
			_, err := os.Stat(lyricDst)
			return errors.Is(err, os.ErrNotExist)
		}})
	if out.Status != ExecPlaced {
		t.Fatalf("应保持 placed，实际 %s（%s）", out.Status, out.Note)
	}
	if _, err := os.Stat(lyricDst); err != nil {
		t.Fatalf("失效前已复制完成的歌词应保留：%v", err)
	}
	if _, err := os.Stat(coverDst); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("租约失效后不应继续复制封面：err=%v", err)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("租约失效后源文件必须保留：%v", err)
	}
	if _, err := os.Stat(lyricSrc); err != nil {
		t.Fatalf("租约失效后源歌词必须保留：%v", err)
	}
	if !hasLeaseExpiredNote(out.Notes) {
		t.Fatalf("应记录租约失效说明，实际 %+v", out.Notes)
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
