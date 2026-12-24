package jobs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/model"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

// 改名成功但曲库保存失败时，必须把文件搬回原位；否则曲库仍指向旧路径，
// 下一次扫描按新路径重建记录，人工标记与歌词关联全部丢失。
func TestRollbackRenamedMovesFileBack(t *testing.T) {
	t.Setenv("TRIM_PKGVAR", t.TempDir())
	store.InitPathsForTest()

	dir := t.TempDir()
	oldPath := filepath.Join(dir, "旧名.flac")
	newPath := filepath.Join(dir, "新名.flac")
	if err := os.WriteFile(newPath, []byte("audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldLrc := filepath.Join(dir, "旧名.lrc")
	newLrc := filepath.Join(dir, "新名.lrc")
	if err := os.WriteFile(newLrc, []byte("[00:01]x"), 0o600); err != nil {
		t.Fatal(err)
	}
	base := model.Track{Path: oldPath, LrcPath: oldLrc}
	fresh := model.Track{Path: newPath, LrcPath: newLrc}

	if ok := rollbackRenamed(base, fresh, Logf); !ok {
		t.Fatal("回滚应成功")
	}
	if _, err := os.Stat(oldPath); err != nil {
		t.Fatalf("音频应回到旧路径：%v", err)
	}
	if _, err := os.Stat(newPath); !os.IsNotExist(err) {
		t.Fatalf("新路径不应残留文件：%v", err)
	}
	if _, err := os.Stat(oldLrc); err != nil {
		t.Fatalf("歌词应回到旧路径：%v", err)
	}
}

// 回滚失败的告警要走任务注入的日志回调，保证持久日志里能按任务 ID 追到。
func TestRollbackRenamedLogsThroughInjectedHook(t *testing.T) {
	dir := t.TempDir()
	oldPath := filepath.Join(dir, "old.flac")
	newPath := filepath.Join(dir, "new.flac")
	for _, p := range []string{oldPath, newPath} {
		if err := os.WriteFile(p, []byte("audio"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	if rollbackRenamed(model.Track{Path: oldPath}, model.Track{Path: newPath},
		func(level, msg string) { got = append(got, level+":"+msg) }) {
		t.Fatal("原位已有同名文件时回滚应失败")
	}
	if len(got) != 1 || !strings.Contains(got[0], "rollback abandoned") {
		t.Fatalf("回滚失败告警应通过注入回调发出，实际 %v", got)
	}
}
