package jobs

import (
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
)

func TestAutoIngestUnknownTargetMayBeNewRecordsUnresolved(t *testing.T) {
	led, err := intake.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "inbox", "new.flac")
	dst := filepath.Join(t.TempDir(), "lib", "album", "song.flac")
	old, err := led.Add(intake.Entry{
		Source: intake.SourceAuto, Src: filepath.Join(t.TempDir(), "inbox", "old.flac"), Dst: dst,
		Size: 8, Status: intake.StatusPlaced,
	})
	if err != nil {
		t.Fatal(err)
	}
	r := &autoIngestRun{led: led}
	it := organize.Item{Src: src, Dst: dst}
	out := organize.Outcome{
		Status: organize.ExecUnknown, TargetMayBeNew: true,
		Note: "提交时目标已存在，结果不明",
		Notes: []organize.NotePart{{
			Text: "提交时目标已存在，结果不明", Code: "organize_commit_exists_unknown",
		}},
	}
	r.settlePlacement(it, integrityFailureSig{Size: 8, MTime: 1}, 8, 123, out)
	if r.failed != 1 || r.newFailed != 1 || r.placed != 0 {
		t.Fatalf("结果不明应计失败并通知一次：%+v", r)
	}
	oldGot, _ := led.FindByID(old.ID)
	if oldGot.Status != intake.StatusSuperseded {
		t.Fatalf("旧同目标自动入库记录应作废，实际 %q", oldGot.Status)
	}
	pending := led.List(10, intake.SourceAuto, intake.StatusUnknown)
	if len(pending) != 1 || pending[0].Dst != dst || pending[0].Src != src {
		t.Fatalf("应登记一条 unknown 待核对记录：%+v", pending)
	}
	if len(pending[0].NoteParts) == 0 || pending[0].NoteParts[0].Code != "organize_commit_exists_unknown" {
		t.Fatalf("待核对记录应保留结构化备注：%+v", pending[0].NoteParts)
	}
	if !intake.IsActionable(pending[0]) || intake.IsPathActionable(pending[0]) {
		t.Fatalf("自动入库结果不明记录应可确认/忽略但禁止撤销：%+v", pending[0])
	}
}

func TestAutoIngestUnknownWithoutNewTargetDoesNotWriteLedger(t *testing.T) {
	led, err := intake.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &autoIngestRun{led: led}
	it := organize.Item{Src: filepath.Join(t.TempDir(), "inbox", "x.flac"), Dst: filepath.Join(t.TempDir(), "lib", "x.flac")}
	r.settlePlacement(it, integrityFailureSig{Size: 1, MTime: 1}, 1, 2, organize.Outcome{
		Status: organize.ExecUnknown, TargetMayBeNew: false, Note: "目标未被改动",
	})
	if r.failed != 1 {
		t.Fatalf("unknown 仍应计失败：%+v", r)
	}
	if got := led.List(10, "", ""); len(got) != 0 {
		t.Fatalf("目标未变时不应登记待核对记录：%+v", got)
	}
}
