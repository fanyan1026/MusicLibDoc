package cue

import (
	"os"
	"path/filepath"
	"testing"
)

// 父路径被普通文件占住时末级必然不存在：POSIX 的 Lstat 返回 ENOTDIR、
// Windows 返回 ErrNotExist，两边都应按“末级不存在”放行，再交给后续报错，
// 不能在 cueAudioInsideDir 就误判成越界。
func TestCueAudioInsideDirParentPathIsFile(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker.mp3")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(blocker, "child.flac")
	if !cueAudioInsideDir(dir, p) {
		t.Fatal("父路径为普通文件时末级不存在应按 absent 放行，交由后续 stat/ffmpeg 报错")
	}
	got, err := groupAudioPath(dir, "missing.flac", false, p)
	if err != nil || got != p {
		t.Fatalf("单 FILE 回落应放行到后续阶段：got=%q err=%v", got, err)
	}
}

// 末级尚不存在时仍必须拒绝父路径经软链逃出 dir 的情况。
func TestCueAudioInsideDirRejectsSymlinkParentOutside(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	link := filepath.Join(dir, "escape")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	if cueAudioInsideDir(dir, filepath.Join(link, "child.flac")) {
		t.Fatal("父目录软链指向库外时，末级不存在的路径也必须拒绝")
	}
}
