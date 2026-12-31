package jobs

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
)

func TestAutoIngestRevertedMatchesSourceFingerprint(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "replaced.flac")
	if err := os.WriteFile(src, []byte("old-content"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour).Truncate(time.Second)
	if err := os.Chtimes(src, old, old); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	led, err := intake.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := led.Add(intake.Entry{
		Source: intake.SourceAuto, Src: src, Status: intake.StatusReverted,
		At: time.Now().Unix(), Size: st.Size(), MTime: st.ModTime().UnixNano(),
	}); err != nil {
		t.Fatal(err)
	}
	reverted := autoIngestReverted(led)
	if !autoIngestWasReverted(src, reverted) {
		t.Fatal("原文件指纹未变化时应保持跳过")
	}

	// 同名替换文件即使保留旧 mtime，只要大小不同就应放行重新自动入库。
	if err := os.WriteFile(src, []byte("new-content-longer"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(src, old, old); err != nil {
		t.Fatal(err)
	}
	if autoIngestWasReverted(src, reverted) {
		t.Fatal("同名替换文件保留旧 mtime 时不能被旧撤销记录永久拦住")
	}

	// 旧账本只用 Size 记录指纹（MTime=0）时：大小不同要放行，同大小同旧
	// mtime 仍跳过，同大小但 mtime 更新也要放行。
	legacy := autoIngestSourcesByStatus(led, intake.StatusReverted)
	stamp := legacy[intake.SourceKey(src)]
	stamp.Size, stamp.MTime = int64(len("old-content")), 0
	legacy[intake.SourceKey(src)] = stamp
	if autoIngestWasReverted(src, legacy) {
		t.Fatal("旧账本仅有大小指纹时，大小变化的替换文件应放行")
	}
	if err := os.WriteFile(src, []byte("old-content"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(src, old, old); err != nil {
		t.Fatal(err)
	}
	if !autoIngestWasReverted(src, legacy) {
		t.Fatal("旧账本仅有大小指纹时，同大小同旧 mtime 应跳过")
	}
	newer := time.Unix(stamp.At+10, 0)
	if err := os.Chtimes(src, newer, newer); err != nil {
		t.Fatal(err)
	}
	if autoIngestWasReverted(src, legacy) {
		t.Fatal("旧账本仅有大小指纹时，mtime 更新的同大小文件应放行")
	}

	// 完全没有指纹的旧账本/墓碑仍按秒级 mtime 回退判断。
	stamp.Size, stamp.MTime = 0, 0
	legacy[intake.SourceKey(src)] = stamp
	if autoIngestWasReverted(src, legacy) {
		t.Fatal("旧账本缺少大小和 mtime 时，mtime 晚于 At 的文件应放行")
	}
	if err := os.Chtimes(src, old, old); err != nil {
		t.Fatal(err)
	}
	if !autoIngestWasReverted(src, legacy) {
		t.Fatal("旧账本缺少大小和 mtime 时应回退到 mtime <= At 判断")
	}
}
