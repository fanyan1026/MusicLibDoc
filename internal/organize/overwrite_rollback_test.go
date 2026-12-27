package organize

// 覆盖整理提交失败后的回滚判定回归：
// 旧文件已成功恢复时必须是明确 failed，不能再因为目标存在误报 unknown；
// 只有回滚失败/目标状态无法判断时才 unknown，并把备份路径交给用户。

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func noteCodeOf(out Outcome) string {
	if len(out.Notes) == 0 {
		return ""
	}
	return out.Notes[len(out.Notes)-1].Code
}

func TestOverwritePublishFailureRestoredIsClearFailure(t *testing.T) {
	root := t.TempDir()
	it := testItem(root)
	if err := os.MkdirAll(filepath.Join(root, "inbox"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := makeWAV(it.Src, 1); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(it.DstDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(it.Dst, []byte("old-target"), 0o644); err != nil {
		t.Fatal(err)
	}

	oldPublish, oldRestore := overwritePublish, overwriteRestore
	t.Cleanup(func() { overwritePublish, overwriteRestore = oldPublish, oldRestore })
	overwritePublish = func(string, string, string) error { return errors.New("simulated publish failure") }
	// overwriteRestore 保留真实实现，验证旧文件确实回到原位。

	out := ExecuteItem(it, ExecOptions{Overwrite: true})
	if out.Status != ExecFailed {
		t.Fatalf("回滚成功应判明确失败，实际 %s：%s", out.Status, out.Note)
	}
	if code := noteCodeOf(out); code != "organize_commit_failed" {
		t.Fatalf("回滚成功应返回 organize_commit_failed，实际 %q", code)
	}
	got, err := os.ReadFile(it.Dst)
	if err != nil {
		t.Fatalf("旧目标应恢复到原位置：%v", err)
	}
	if string(got) != "old-target" {
		t.Fatalf("目标内容不是旧文件：%q", got)
	}
}

// 发布失败后目标位置仍有文件且回滚不了：目标可能已是新文件，必须带出 TargetMayBeNew。
func TestOverwritePublishFailureTargetExistsMarksTargetMayBeNew(t *testing.T) {
	root := t.TempDir()
	it := testItem(root)
	if err := os.MkdirAll(filepath.Join(root, "inbox"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := makeWAV(it.Src, 1); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(it.DstDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(it.Dst, []byte("old-target"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldPublish, oldRestore := overwritePublish, overwriteRestore
	t.Cleanup(func() { overwritePublish, overwriteRestore = oldPublish, oldRestore })
	overwritePublish = func(_, dst, _ string) error {
		// 模拟新文件已就位但发布调用返回失败。Linux 上旧目标备份是硬链接，
		// 必须删掉目标再写新文件（替换 inode），否则原地截断会连备份一起改掉。
		if err := os.Remove(dst); err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("remove old target: %v", err)
		}
		if err := os.WriteFile(dst, []byte("new-target-possibly-placed"), 0o644); err != nil {
			t.Errorf("write new target: %v", err)
		}
		return errors.New("simulated publish failure after target replaced")
	}
	overwriteRestore = func(string, string) error { return errors.New("simulated restore failure") }

	out := ExecuteItem(it, ExecOptions{Overwrite: true})
	if out.Status != ExecUnknown || noteCodeOf(out) != "organize_commit_exists_unknown" {
		t.Fatalf("应判 unknown/organize_commit_exists_unknown：%s %q %s", out.Status, noteCodeOf(out), out.Note)
	}
	if !out.TargetMayBeNew {
		t.Fatal("目标位置仍有文件时必须标记 TargetMayBeNew，调用方才能收口旧账本记录")
	}
}

// 交换未能回退时目标位置就是新文件，同样必须标记 TargetMayBeNew。
func TestOverwriteExchangeUndoFailedMarksTargetMayBeNew(t *testing.T) {
	root := t.TempDir()
	it := testItem(root)
	if err := os.MkdirAll(filepath.Join(root, "inbox"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := makeWAV(it.Src, 1); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(it.DstDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(it.Dst, []byte("old-target"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldPublish := overwritePublish
	t.Cleanup(func() { overwritePublish = oldPublish })
	overwritePublish = func(string, string, string) error {
		return fmt.Errorf("simulated exchange undo failure: %w", errOverwriteExchangeUndoFailed)
	}
	out := ExecuteItem(it, ExecOptions{Overwrite: true})
	if out.Status != ExecUnknown || noteCodeOf(out) != "organize_commit_exists_unknown" {
		t.Fatalf("应判 unknown/organize_commit_exists_unknown：%s %q %s", out.Status, noteCodeOf(out), out.Note)
	}
	if !out.TargetMayBeNew {
		t.Fatal("交换未回退时目标可能已是新文件，必须标记 TargetMayBeNew")
	}
}

func TestOverwritePublishFailureRollbackFailedIsUnknownWithBackup(t *testing.T) {
	root := t.TempDir()
	it := testItem(root)
	if err := os.MkdirAll(filepath.Join(root, "inbox"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := makeWAV(it.Src, 1); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(it.DstDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(it.Dst, []byte("old-target"), 0o644); err != nil {
		t.Fatal(err)
	}

	oldPublish, oldRestore := overwritePublish, overwriteRestore
	t.Cleanup(func() { overwritePublish, overwriteRestore = oldPublish, oldRestore })
	overwritePublish = func(_ string, dst, _ string) error {
		// 模拟发布失败且目标位置在窗口期被清空（Windows 备份已挪走 / Unix 链接被删）。
		_ = os.Remove(dst)
		return errors.New("simulated publish failure")
	}
	overwriteRestore = func(string, string) error { return errors.New("simulated restore failure") }

	out := ExecuteItem(it, ExecOptions{Overwrite: true})
	if out.Status != ExecUnknown {
		t.Fatalf("回滚失败应判 unknown 交人工确认，实际 %s：%s", out.Status, out.Note)
	}
	if code := noteCodeOf(out); code != "organize_commit_rollback_failed" {
		t.Fatalf("回滚失败应返回 organize_commit_rollback_failed，实际 %q", code)
	}
	params := out.Notes[len(out.Notes)-1].Params
	backup, _ := params["backup"].(string)
	if backup == "" {
		t.Fatalf("回滚失败必须给出备份路径：%+v", params)
	}
	if got, err := os.ReadFile(backup); err != nil || string(got) != "old-target" {
		t.Fatalf("备份文件应保留旧内容：%q err=%v", got, err)
	}
}
