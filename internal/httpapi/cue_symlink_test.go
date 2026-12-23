package httpapi

import (
	"os"
	"path/filepath"
	"testing"
)

// CUE 候选列表不能把文件软链列成整轨来源：即使服务端路径校验已拒绝，
// 也不该在界面上诱导用户点选一个会跟随到库外的软链。
func TestCueAudioCandidatesSkipsFileSymlink(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real.flac")
	if err := os.WriteFile(real, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.flac")
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.flac")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("当前系统不允许创建软链: %v", err)
	}
	got := cueAudioCandidates(dir)
	if len(got) != 1 || got[0] != "real.flac" {
		t.Fatalf("只应列出普通音频文件，不能包含文件软链：%v", got)
	}
}
