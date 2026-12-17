package httpapi

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/core"
)

// 回归：手动入库的源路径必须在待整理/音乐目录内，
// 否则已认证用户可借「入库 + 删源」删除白名单外的文件。
func TestIntakeSourceAllowed(t *testing.T) {
	root := t.TempDir()
	inbox := t.TempDir()
	outside := t.TempDir()
	cfg := core.Obj{
		"music_dirs": []interface{}{root},
		"organize":   core.Obj{"inbox": inbox},
	}
	inFile := filepath.Join(inbox, "a.flac")
	rootFile := filepath.Join(root, "分类", "a.flac")
	outFile := filepath.Join(outside, "a.flac")
	for _, p := range []string{inFile, rootFile, outFile} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if !IntakeSourceAllowed(cfg, root, inFile) {
		t.Fatal("待整理目录内的源文件应允许")
	}
	if !IntakeSourceAllowed(cfg, root, rootFile) {
		t.Fatal("音乐目录内的源文件应允许")
	}
	if IntakeSourceAllowed(cfg, root, outFile) {
		t.Fatal("音乐目录外的源文件必须拒绝")
	}
	// 目标库根即使不在 music_dirs 里也应放行（配置只填了 organize.root 的常见情况）。
	cfg2 := core.Obj{"organize": core.Obj{"root": root}}
	if !IntakeSourceAllowed(cfg2, root, rootFile) {
		t.Fatal("目标音乐库内的源文件应允许")
	}
}
