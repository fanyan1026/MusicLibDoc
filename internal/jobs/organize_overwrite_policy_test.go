package jobs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
)

// 批量整理和自动入库共用同一条覆盖放行规则：只有规划阶段明确判为
// exists + replace 的同名冲突才允许覆盖，dup/unknown/skip* 永远不行。
func TestOrganizeOverwriteOnlyReplace(t *testing.T) {
	cases := []struct {
		name string
		it   organize.Item
		want bool
	}{
		{"replace", organize.Item{Conflict: "exists", Verdict: "replace"}, true},
		{"skip_lower", organize.Item{Conflict: "exists", Verdict: "skip_lower"}, false},
		{"skip_unknown", organize.Item{Conflict: "exists", Verdict: "skip_unknown"}, false},
		{"skip", organize.Item{Conflict: "exists", Verdict: "skip"}, false},
		{"exists_no_verdict", organize.Item{Conflict: "exists"}, false},
		{"dup", organize.Item{Conflict: "dup", Verdict: "replace"}, false},
		{"unknown", organize.Item{Conflict: "unknown", Verdict: "replace"}, false},
		{"blocked_replace", organize.Item{Blocked: true, Conflict: "exists", Verdict: "replace"}, false},
		{"clean", organize.Item{}, false},
	}
	for _, c := range cases {
		if got := organizeOverwrite(c.it); got != c.want {
			t.Errorf("%s: organizeOverwrite=%v，应为 %v", c.name, got, c.want)
		}
	}
}

// 自动入库的静置闸门：replace 冲突在文件静置够久后应放行；quality/never 判
// 跳过的冲突仍必须拦住，不能借自动入库绕过用户的覆盖策略。
func TestAutoIngestReadyAllowsOnlyReplaceConflict(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "old.wav")
	if err := writeTestWAV(src, 1); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-10 * time.Minute)
	if err := os.Chtimes(src, old, old); err != nil {
		t.Fatal(err)
	}
	base := organize.Item{Src: src, Dst: filepath.Join(dir, "lib", "x.wav")}

	replace := base
	replace.Conflict = "exists"
	replace.Verdict = "replace"
	if !autoIngestReady(replace, time.Minute) {
		t.Fatal("replace 冲突静置够久后应能自动入库覆盖")
	}
	for _, verdict := range []string{"skip", "skip_lower", "skip_unknown", ""} {
		blocked := base
		blocked.Conflict = "exists"
		blocked.Verdict = verdict
		if autoIngestReady(blocked, time.Minute) {
			t.Fatalf("verdict=%q 的冲突不应放行自动入库", verdict)
		}
	}
	dup := base
	dup.Conflict = "dup"
	if autoIngestReady(dup, time.Minute) {
		t.Fatal("dup 冲突不应放行自动入库")
	}
}

// 整理批量覆盖入库后要作废旧账本里指向同一 Dst 的记录：否则「最近入库」
// 会重复显示新旧两条，撤销旧记录还可能搬错文件。非覆盖项不能动旧记录。
func TestOrganizeFlushLedgerVoidsOverwrittenOldRecords(t *testing.T) {
	led, err := intake.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	overDst := filepath.Join(t.TempDir(), "lib", "song.mp3")
	plainDst := filepath.Join(t.TempDir(), "lib", "plain.mp3")
	oldScanned, err := led.Add(intake.Entry{Source: intake.SourceManual, Src: "old1", Dst: overDst, Status: intake.StatusScanned})
	if err != nil {
		t.Fatal(err)
	}
	oldPlaced, err := led.Add(intake.Entry{Source: intake.SourceAuto, Src: "old2", Dst: overDst, Status: intake.StatusPlaced})
	if err != nil {
		t.Fatal(err)
	}
	plainOld, err := led.Add(intake.Entry{Source: intake.SourceManual, Src: "old3", Dst: plainDst, Status: intake.StatusPlaced})
	if err != nil {
		t.Fatal(err)
	}
	r := &organizeRun{j: &Job{}, ledgerRef: led, pending: []pendingIntake{
		{
			it:    organize.Item{Src: "new-src", Dst: overDst, Conflict: "exists", Verdict: "replace"},
			entry: intake.Entry{Source: intake.SourceInbox, Src: "new-src", Dst: overDst, Status: intake.StatusPlaced},
			out:   organize.Outcome{Status: organize.ExecPlaced},
		},
		{
			it:    organize.Item{Src: "plain-src", Dst: plainDst},
			entry: intake.Entry{Source: intake.SourceInbox, Src: "plain-src", Dst: plainDst, Status: intake.StatusPlaced},
			out:   organize.Outcome{Status: organize.ExecPlaced},
		},
	}}
	r.flushLedger()
	if len(r.pending) != 0 || r.ledgerFailed != 0 {
		t.Fatalf("批量记账应完成：pending=%d ledgerFailed=%d", len(r.pending), r.ledgerFailed)
	}
	for _, id := range []string{oldScanned.ID, oldPlaced.ID} {
		if e, ok := led.FindByID(id); !ok || e.Status != intake.StatusSuperseded {
			t.Fatalf("被覆盖目标的旧记录 %s 应作废：%+v", id, e)
		}
	}
	if e, _ := led.FindByID(plainOld.ID); e.Status != intake.StatusPlaced {
		t.Fatalf("非覆盖项不应动旧记录：%+v", e)
	}
	if got := led.List(0, intake.SourceInbox, intake.StatusPlaced); len(got) != 2 {
		t.Fatalf("应只留下两条新记录：%+v", got)
	}
}

// 自动入库覆盖已有文件后同样作废旧账本记录，新记录保持 placed 且计成功。
func TestAutoIngestPlaceOneOverwriteVoidsOldLedger(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "inbox", "over.wav")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeTestWAV(src, 1); err != nil {
		t.Fatal(err)
	}
	dstDir := filepath.Join(root, "lib", "歌手", "专辑")
	dst := filepath.Join(dstDir, "over.wav")
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	led, err := intake.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old, err := led.Add(intake.Entry{Source: intake.SourceAuto, Src: "older", Dst: dst, Status: intake.StatusScanned})
	if err != nil {
		t.Fatal(err)
	}
	item := organize.Item{
		Src: src, DstDir: dstDir, Dst: dst, DstName: "over.wav",
		Conflict: "exists", Verdict: "replace",
	}
	r := &autoIngestRun{led: led, res: &organize.CollectResult{Root: root}, deleteSource: false}
	r.placeOne(item)

	if r.placed != 1 || r.failed != 0 {
		t.Fatalf("覆盖落位应计成功：placed=%d failed=%d 原因=%q", r.placed, r.failed, r.firstFail)
	}
	if e, ok := led.FindByID(old.ID); !ok || e.Status != intake.StatusSuperseded {
		t.Fatalf("旧记录应作废：%+v", e)
	}
	entries := led.List(0, intake.SourceAuto, intake.StatusPlaced)
	if len(entries) != 1 || entries[0].Dst != dst || entries[0].Src != src {
		t.Fatalf("应只留下新的自动入库记录：%+v", entries)
	}
}

// 批量记账失败时，新追加的记账失败说明必须保留此前的随行文件备注，
// 并带出可本地化的 note_code，不能直接覆盖 Note 导致前端日志丢信息。
func TestOrganizeFlushLedgerFailureKeepsNotesAndCode(t *testing.T) {
	ledDir := t.TempDir()
	led, err := intake.Open(ledDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(ledDir, "intake.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := &organizeRun{j: &Job{}, ledgerRef: led, pending: []pendingIntake{{
		it:    organize.Item{Src: "new-src", Dst: "new-dst"},
		entry: intake.Entry{Source: intake.SourceInbox, Src: "new-src", Dst: "new-dst", Status: intake.StatusPlaced},
		out: organize.Outcome{
			Status: organize.ExecPlaced,
			Note:   "同名歌词已存在，未覆盖",
			Notes:  []organize.NotePart{{Text: "同名歌词已存在，未覆盖", Code: "organize_lyric_differs"}},
		},
	}}}
	r.flushLedger()
	if r.ledgerFailed != 1 || len(r.details) != 1 || r.details[0].Status != organize.ExecUnknown {
		t.Fatalf("记账失败应标为 unknown 并计入 ledgerFailed：failed=%d details=%+v", r.ledgerFailed, r.details)
	}
	if note := r.details[0].Note; !strings.Contains(note, "同名歌词已存在") || !strings.Contains(note, "入库记账失败") {
		t.Fatalf("记账失败说明不能覆盖原有备注：%q", note)
	}
	raw, err := json.Marshal(r.j.Logs)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"note_code":"intake_ledger_save_failed"`) {
		t.Fatalf("任务日志应带 intake_ledger_save_failed 说明：%s", raw)
	}
}
