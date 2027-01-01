package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func setupAppIntakeDir(t *testing.T) (*intake.Ledger, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()
	led, err := intake.Default()
	if err != nil {
		t.Fatal(err)
	}
	return led, dir
}

func TestRevertAndMoveRejectUncertainRecovered(t *testing.T) {
	led, dir := setupAppIntakeDir(t)
	src := filepath.Join(dir, "inbox", "a.flac")
	dst := filepath.Join(dir, "music", "album", "a.flac")
	e, err := led.Add(intake.Entry{
		Src: src, Dst: dst, Size: 10, Status: intake.StatusUnknown,
		Note: "上次整理中断", NoteParts: []intake.NotePart{{
			Text: "上次整理中断", Code: "intake_note_organize_recovered_uncertain",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, fail := New().Intake.Revert(IntakeRevertCommand{ID: e.ID}); fail == nil || fail.Code != "intake_path_locked" || fail.Status != 409 {
		t.Fatalf("uncertain 撤销应返回 409 intake_path_locked：%+v", fail)
	}
	if _, fail := New().Intake.Move(IntakeMoveCommand{ID: e.ID, Dst: filepath.Join(dir, "music", "other.flac")}); fail == nil || fail.Code != "intake_path_locked" || fail.Status != 409 {
		t.Fatalf("uncertain 改路径应返回 409 intake_path_locked：%+v", fail)
	}
	if fail := New().Intake.Mark(IntakeMarkCommand{ID: e.ID, Review: intake.ReviewOK}); fail != nil {
		t.Fatalf("uncertain 仍应允许确认：%+v", fail)
	}
	got, _ := led.FindByID(e.ID)
	if got.Status != intake.StatusUnknown || got.Review != intake.ReviewOK {
		t.Fatalf("确认后应保持 unknown + review ok：%+v", got)
	}
	if fail := New().Intake.Forget(e.ID); fail != nil {
		t.Fatalf("uncertain 仍应允许忽略：%+v", fail)
	}
	got, _ = led.FindByID(e.ID)
	if got.Status != intake.StatusIgnored {
		t.Fatalf("忽略后应变为 ignored，实际 %q", got.Status)
	}
}

func TestApplyOrganizeOneUnknownRecordsUnresolvedAndSupersedesOld(t *testing.T) {
	led, dir := setupAppIntakeDir(t)
	root := filepath.Join(dir, "music")
	inbox := filepath.Join(dir, "inbox")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(inbox, "a.mp3")
	writeTestFile(t, src, "\xff\xfb\x90\x64\x00\x00\x00\x00")
	dst := filepath.Join(root, "out", "a.mp3")
	old, err := led.Add(intake.Entry{
		Source: intake.SourceInbox, Src: filepath.Join(inbox, "old.mp3"), Dst: dst,
		Size: 8, Status: intake.StatusPlaced,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, dst, "new-target-content")
	wantHash, err := intake.HashFile(dst)
	if err != nil || wantHash == "" {
		t.Fatalf("准备目标哈希失败：%q err=%v", wantHash, err)
	}
	if got := resolveOrganizeOneHash(dst, "executor-hash"); got != "executor-hash" {
		t.Fatalf("应优先复用执行器哈希，实际 %q", got)
	}
	oldExec := organizeOneExecute
	t.Cleanup(func() { organizeOneExecute = oldExec })
	organizeOneExecute = func(organize.Item, organize.ExecOptions) organize.Outcome {
		return organize.Outcome{
			Status: organize.ExecUnknown, TargetMayBeNew: true,
			Note: "提交时目标已存在，结果不明",
			Notes: []organize.NotePart{{
				Text: "提交时目标已存在，结果不明", Code: "organize_commit_exists_unknown",
			}},
		}
	}
	res, fail := New().Organize.ApplyOne(OrganizeOneCommand{
		Src: src, Dst: dst,
		Config:         OrganizeOneConfig{Root: root, Inbox: inbox},
		Overwrite:      true,
		CheckIntegrity: func(string) IngestIntegrityResult { return IngestIntegrityResult{OK: true} },
	})
	if fail != nil {
		t.Fatalf("结果不明不应作为校验失败返回：%+v", fail)
	}
	if res.Outcome.Status != organize.ExecUnknown || res.LedgerWarning != "" {
		t.Fatalf("应返回 unknown 且成功登记待核对：%+v", res)
	}
	oldGot, _ := led.FindByID(old.ID)
	if oldGot.Status != intake.StatusSuperseded {
		t.Fatalf("旧同目标记录应原子作废，实际 %q", oldGot.Status)
	}
	pending := led.List(10, intake.SourceInbox, intake.StatusUnknown)
	if len(pending) != 1 || pending[0].Dst != dst || pending[0].Src != src {
		t.Fatalf("应登记一条 unknown 待核对记录：%+v", pending)
	}
	if len(pending[0].NoteParts) == 0 || pending[0].NoteParts[0].Code != "organize_commit_exists_unknown" {
		t.Fatalf("待核对记录应保留结构化备注：%+v", pending[0].NoteParts)
	}
	if pending[0].Hash != wantHash || pending[0].DstHash != wantHash {
		t.Fatalf("待核对记录应带目标内容哈希：Hash=%q DstHash=%q want=%q", pending[0].Hash, pending[0].DstHash, wantHash)
	}
}
