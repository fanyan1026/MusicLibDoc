package organize

import (
	"errors"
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
	if err := RevertItemConfirmed(src, dst, root, []string{root, inbox}, st.Size(), 0, true); err != nil {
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

// 部分完成（音频已回到原位置、库内源文件仍在）重试撤销应清掉库内副本并成功，
// 不能因为目标已存在就返回“目标已存在”把用户卡死。
func TestRevertItemFinishesPartialWhenSourceAlreadyRestored(t *testing.T) {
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
	data, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, data, 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if err := RevertItemConfirmed(src, dst, root, []string{root, inbox}, st.Size(), 0, true); err != nil {
		t.Fatalf("部分完成重试应成功：%v", err)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("原位置文件不应丢失：%v", err)
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("重试成功后库内残留应清理：%v", err)
	}
}

// 上一次已把音频搬回且删掉库内文件、但账本保存失败：重试时库内已无文件，
// 只要原位置文件符合入库指纹，应按已完成撤销结案。
func TestRevertItemRetryAfterTargetAlreadyMoved(t *testing.T) {
	root := t.TempDir()
	inbox := t.TempDir()
	src := filepath.Join(inbox, "歌.wav")
	if err := makeWAV(src, 1); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(root, "专辑", "歌.wav")
	if err := RevertItemConfirmed(src, dst, root, []string{root, inbox}, st.Size(), 0, true); err != nil {
		t.Fatalf("目标已退回原处时重试应幂等成功：%v", err)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("原位置文件不应被破坏：%v", err)
	}
}

// 部分完成时若原位置文件内容与库内不一致，必须保留两份并继续报 partial，绝不覆盖或删除。
func TestRevertItemPartialKeepsBothWhenContentsDiffer(t *testing.T) {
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
	data, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	changed := append([]byte(nil), data...)
	changed[len(changed)/2] ^= 0xFF
	if err := os.WriteFile(src, changed, 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	err = RevertItemConfirmed(src, dst, root, []string{root, inbox}, st.Size(), 0, true)
	if !errors.Is(err, ErrRevertPartial) || !errors.Is(err, ErrRevertConflict) {
		t.Fatalf("内容不同应返回 ErrRevertPartial + ErrRevertConflict，实际 %v", err)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("原位置文件应保留：%v", err)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("库内文件应保留交人工核对：%v", err)
	}
}

// 打开失败属于 I/O 错误，必须返回 error 而不是 (false,nil) 被误报为内容冲突。
func TestSameRevertContentCheckedReturnsErrorOnOpenFailure(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.bin")
	existing := filepath.Join(dir, "existing.bin")
	if err := os.WriteFile(existing, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	same, err := sameRevertContentChecked(missing, existing, nil)
	if same || err == nil {
		t.Fatalf("打开失败应返回 error，实际 same=%v err=%v", same, err)
	}
	if errors.Is(err, ErrRevertPartial) {
		t.Fatalf("I/O 错误不能被包装成 ErrRevertPartial：%v", err)
	}
}

// 部分撤销续作阶段的 I/O 错误要保留独立分类：既不是内容冲突，也不能被上层
// 当成普通 500 吞掉提示；租约失效仍保持专门的 ErrLeaseExpired。
func TestWrapPartialRevertIOKeepsClassification(t *testing.T) {
	base := errors.New("read failure")
	err := wrapPartialRevertIO(base, "无法确认原位置文件状态")
	if !errors.Is(err, ErrRevertPartialIO) || !errors.Is(err, base) {
		t.Fatalf("应包装为 ErrRevertPartialIO 并保留原因链：%v", err)
	}
	if errors.Is(err, ErrRevertPartial) || errors.Is(err, ErrRevertConflict) {
		t.Fatalf("I/O 错误不应命中内容冲突/部分冲突分类：%v", err)
	}
	if got := wrapPartialRevertIO(base, ""); !errors.Is(got, ErrRevertPartialIO) || !errors.Is(got, base) {
		t.Fatalf("缺少上下文时也应包装为 ErrRevertPartialIO 并保留原因链：%v", got)
	}
	if got := wrapPartialRevertIO(ErrLeaseExpired, "x"); !errors.Is(got, ErrLeaseExpired) || errors.Is(got, ErrRevertPartialIO) {
		t.Fatalf("租约失效应保持 ErrLeaseExpired：%v", got)
	}
}

func TestSameRevertContentCheckedDistinguishesContentFromIO(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a.bin")
	b := filepath.Join(dir, "b.bin")
	if err := os.WriteFile(a, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte("abd"), 0o600); err != nil {
		t.Fatal(err)
	}
	same, err := sameRevertContentChecked(a, b, nil)
	if same || err != nil {
		t.Fatalf("内容不同应返回 (false,nil)，实际 same=%v err=%v", same, err)
	}
}
