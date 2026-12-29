package jobs

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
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

// Windows 仅大小写改名：回滚时新旧路径 os.Stat 都成功但指向同一文件，
// 不能误判成“原位已有同名文件”而放弃整个回滚。
func TestRollbackRenamedRestoresWindowsCaseOnlyRename(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("仅 Windows 文件系统大小写不敏感")
	}
	dir := t.TempDir()
	oldAudio := filepath.Join(dir, "song.flac")
	newAudio := filepath.Join(dir, "Song.flac")
	oldLrc := filepath.Join(dir, "song.lrc")
	newLrc := filepath.Join(dir, "Song.lrc")
	if err := os.WriteFile(oldAudio, []byte("audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldLrc, []byte("[00:01]x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(oldAudio, newAudio); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(oldLrc, newLrc); err != nil {
		t.Fatal(err)
	}
	var got []string
	if ok := rollbackRenamed(model.Track{Path: oldAudio, LrcPath: oldLrc},
		model.Track{Path: newAudio, LrcPath: newLrc},
		func(level, msg string) { got = append(got, level+":"+msg) }); !ok {
		t.Fatalf("仅大小写改名回滚应成功，日志=%v", got)
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, e := range ents {
		names[e.Name()] = true
	}
	if !names["song.flac"] || !names["song.lrc"] || names["Song.flac"] || names["Song.lrc"] {
		t.Fatalf("磁盘文件名应恢复原始大小写：%v", names)
	}
}

// 同一 inode 的两个名字（硬链接/大小写）不算回滚冲突，不能报“原位已有文件”。
func TestRollbackRenamedTreatsSameFileAsNotConflict(t *testing.T) {
	dir := t.TempDir()
	oldPath := filepath.Join(dir, "old.flac")
	newPath := filepath.Join(dir, "new.flac")
	if err := os.WriteFile(newPath, []byte("audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(newPath, oldPath); err != nil {
		t.Skipf("当前文件系统不支持硬链接：%v", err)
	}
	if ok := rollbackRenamed(model.Track{Path: oldPath}, model.Track{Path: newPath}, Logf); !ok {
		t.Fatal("同一文件的两个名字不应按冲突处理")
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

// 歌词回滚失败不能只记 WARN 后继续返回 true，否则上层会误报已搬回原位。
func TestRollbackRenamedMarksLyricsFailureAsFailed(t *testing.T) {
	dir := t.TempDir()
	newLrc := filepath.Join(dir, "new.lrc")
	if err := os.WriteFile(newLrc, []byte("[00:01]x"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldLrc := filepath.Join(dir, "missing-parent", "old.lrc")

	var got []string
	if rollbackRenamed(model.Track{LrcPath: oldLrc}, model.Track{LrcPath: newLrc},
		func(level, msg string) { got = append(got, level+":"+msg) }) {
		t.Fatal("歌词回滚失败时应返回 false")
	}
	if len(got) != 1 || !strings.HasPrefix(got[0], "ERROR:") || !strings.Contains(got[0], "Lyrics rename rollback failed") {
		t.Fatalf("歌词回滚失败应按 ERROR 走注入日志，实际 %v", got)
	}
	if _, err := os.Stat(newLrc); err != nil {
		t.Fatalf("回滚失败时不应误删新路径歌词：%v", err)
	}
}

func TestRollbackRenamedLyricsCollisionReportsFailure(t *testing.T) {
	dir := t.TempDir()
	oldLrc := filepath.Join(dir, "old.lrc")
	newLrc := filepath.Join(dir, "new.lrc")
	for _, p := range []string{oldLrc, newLrc} {
		if err := os.WriteFile(p, []byte("[00:01]x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	if rollbackRenamed(model.Track{LrcPath: oldLrc}, model.Track{LrcPath: newLrc},
		func(level, msg string) { got = append(got, level+":"+msg) }) {
		t.Fatal("新旧歌词同时存在时无法确认旧歌词，回滚不能报成功")
	}
	if len(got) != 1 || !strings.HasPrefix(got[0], "ERROR:") || !strings.Contains(got[0], "both new and original lyrics exist") {
		t.Fatalf("歌词碰撞应记 ERROR，实际 %v", got)
	}
}

// 只改歌词路径的曲目回滚失败必须计入 notRolled，并让整批进入 rollback 原因码；
// 没有路径变更的纯标签修复不应被算作「已把改名的文件搬回原位」。
func TestFixRunReportSaveFailureCountsLyricsOnlyRollbackFailure(t *testing.T) {
	dir := t.TempDir()
	audio := filepath.Join(dir, "same.flac")
	newLrc := filepath.Join(dir, "new.lrc")
	if err := os.WriteFile(newLrc, []byte("[00:01]x"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldLrc := filepath.Join(dir, "missing-parent", "old.lrc")

	j := &Job{JobState: jobState{Status: "running", Logs: []model.JobLog{}, Summary: map[string]any{}}, ID: "fix-lrc"}
	r := &fixRun{j: j}
	r.pendingBase = []model.Track{
		{ID: "a", Path: audio, LrcPath: oldLrc},
		{ID: "b", Path: audio, LrcPath: oldLrc},
	}
	r.pendingFresh = []model.Track{
		{ID: "a", Path: audio, LrcPath: newLrc},
		{ID: "b", Path: audio, LrcPath: oldLrc},
	}
	r.pendingApplied = []jobDoneItem{
		{ID: "a", Action: "rename_lrc"},
		{ID: "b", Action: "to_simplified"},
	}
	r.reportSaveFailure(errors.New("磁盘已满"))

	codes := map[string]bool{}
	for _, l := range j.Logs {
		codes[l.LogCode] = true
	}
	if codes["fix_rollback_ok"] || !codes["fix_rollback_fail"] {
		t.Fatalf("应只记录回滚失败日志，实际 %v", j.Logs)
	}
	for _, row := range r.failed {
		if row.ReasonCode != "library_save_failed_rollback" {
			t.Fatalf("有歌词回滚失败时整批应使用 rollback 原因码：%+v", row)
		}
	}
	if _, err := os.Stat(newLrc); err != nil {
		t.Fatalf("回滚失败时新歌词应保留：%v", err)
	}
}
