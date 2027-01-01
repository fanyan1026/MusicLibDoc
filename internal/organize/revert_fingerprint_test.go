package organize

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 账本缺少大小但有 mtime 时：mtime 一致才允许撤销，不一致必须要求人工确认。
func TestRevertItemMTimeFallback(t *testing.T) {
	root := t.TempDir()
	inbox := t.TempDir()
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
	src := filepath.Join(inbox, "歌.wav")
	err = RevertItemConfirmed(src, dst, root, []string{root, inbox}, 0, st.ModTime().Add(time.Second).UnixNano(), true)
	if !errors.Is(err, ErrRevertNeedsConfirm) {
		t.Fatalf("mtime 不一致应要求确认：%v", err)
	}
	if _, statErr := os.Stat(dst); statErr != nil {
		t.Fatalf("拒绝时不应移动文件：%v", statErr)
	}
	if err := RevertItemConfirmed(src, dst, root, []string{root, inbox}, 0, st.ModTime().UnixNano(), true); err != nil {
		t.Fatalf("mtime 一致应允许撤销：%v", err)
	}
	if _, err := os.Stat(src); err != nil {
		t.Fatalf("撤销后应回到源路径：%v", err)
	}
}

// 大小和 mtime 都缺失（旧版空记录）不能自动撤销，必须交人工确认。
func TestRevertItemUnknownFingerprintNeedsConfirm(t *testing.T) {
	root := t.TempDir()
	inbox := t.TempDir()
	dst := filepath.Join(root, "专辑", "歌.wav")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := makeWAV(dst, 1); err != nil {
		t.Fatal(err)
	}
	err := RevertItem(filepath.Join(inbox, "歌.wav"), dst, root, []string{root, inbox}, 0, 0)
	if !errors.Is(err, ErrRevertNeedsConfirm) {
		t.Fatalf("无指纹记录应要求确认：%v", err)
	}
	if _, statErr := os.Stat(dst); statErr != nil {
		t.Fatalf("拒绝时库内文件不应被移动：%v", statErr)
	}
}

// 整理落位锁必须同时覆盖源与目标：只锁目标挡不住改标签只锁单文件。
func TestLockItemPathsCoversSourceAndDest(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "in", "a.flac")
	dst := filepath.Join(dir, "out", "a.flac")
	unlockSrc := store.LockPaths(src)
	acquired := make(chan func(), 1)
	go func() {
		acquired <- lockItemPaths(Item{Src: src, Dst: dst})
	}()
	select {
	case <-acquired:
		t.Fatal("源文件被单独锁住时，整理落位锁不应立即拿到")
	case <-time.After(50 * time.Millisecond):
	}
	unlockSrc()
	select {
	case unlock := <-acquired:
		unlock()
	case <-time.After(time.Second):
		t.Fatal("源文件解锁后整理落位锁应能拿到")
	}
}
