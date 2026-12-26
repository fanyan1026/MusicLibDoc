package intake

// 整理预写日志：落位前登记，批量提交后清理，崩溃后恢复为待核对。

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPendingJournalRecoversPlacedEntryAfterCrash(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "lib", "a.flac")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	// 模拟真实的「先写预写日志，再落位」顺序：登记时目标还不存在。
	e, err := led.BeginPending(Entry{
		Source: SourceInbox, Src: filepath.Join(dir, "inbox", "a.flac"), Dst: dst,
		Size: 3, JobID: "job-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	sidecar := dst + ".lrc"
	if err := led.MarkPendingPlaced(e.ID, []string{sidecar}); err != nil {
		t.Fatal(err)
	}
	// 不调用 AddMany/CommitPending，直接重新打开模拟批量提交前崩溃。
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := reopened.FindByID(e.ID)
	if !ok {
		t.Fatal("崩溃后应恢复出待核对记录")
	}
	if got.Status != StatusUnknown {
		t.Fatalf("恢复记录状态应为 unknown，实际 %q", got.Status)
	}
	if len(got.Sidecars) != 1 || got.Sidecars[0] != sidecar {
		t.Fatalf("恢复记录应保留随行文件列表：%v", got.Sidecars)
	}
	if got.JobID != "job-1" {
		t.Fatalf("恢复记录应保留任务 ID：%q", got.JobID)
	}
	if !hasNoteCode(got.NoteParts, "intake_note_organize_recovered") {
		t.Fatalf("恢复记录应带恢复备注码：%+v", got.NoteParts)
	}
	if _, err := os.Stat(filepath.Join(dir, "intake.json.pending")); !os.IsNotExist(err) {
		t.Fatalf("恢复完成应清理预写日志：%v", err)
	}
	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, x := range again.entries {
		if x.ID == e.ID {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("再次打开不应重复恢复：count=%d", n)
	}
}

func TestPendingJournalDropsUnmovedEntry(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = led.BeginPending(Entry{
		Source: SourceInbox, Src: filepath.Join(dir, "inbox", "never-moved.flac"),
		Dst: filepath.Join(dir, "lib", "never-moved.flac"), Size: 1, JobID: "job-2",
	})
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(reopened.entries) != 0 {
		t.Fatalf("目标不存在的未落位记录不应恢复：%+v", reopened.entries)
	}
	if _, err := os.Stat(filepath.Join(dir, "intake.json.pending")); !os.IsNotExist(err) {
		t.Fatalf("处理完应删除预写日志：%v", err)
	}
}

func TestPendingJournalDropsUnchangedExistingTarget(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "lib", "old.flac")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := led.BeginPending(Entry{
		Source: SourceInbox, Src: filepath.Join(dir, "inbox", "old.flac"), Dst: dst, Size: 3,
	}); err != nil {
		t.Fatal(err)
	}
	// 覆盖前目标仍在且未变化：说明崩溃发生在提交替换之前，不应误报已落位。
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(reopened.entries) != 0 {
		t.Fatalf("覆盖前目标未变化不应恢复：%+v", reopened.entries)
	}
}

func TestPendingJournalCommitRemovesRecord(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "lib", "done.flac")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	e, err := led.BeginPending(Entry{
		Source: SourceInbox, Src: filepath.Join(dir, "inbox", "done.flac"), Dst: dst, Size: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := led.AddMany([]Entry{e})
	if err != nil {
		t.Fatal(err)
	}
	if err := led.CommitPending([]string{saved[0].ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "intake.json.pending")); !os.IsNotExist(err) {
		t.Fatalf("批量提交成功后应清理预写日志：%v", err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := reopened.FindByID(e.ID)
	if !ok || got.Status != StatusPlaced {
		t.Fatalf("提交后的记录应保持 placed 且不重复：%+v ok=%v", got, ok)
	}
	if len(reopened.entries) != 1 {
		t.Fatalf("不应产生重复恢复记录：%d", len(reopened.entries))
	}
}

func TestPendingJournalDoneMarkerReplays(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "lib", "skip.flac")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("existing"), 0o644); err != nil {
		t.Fatal(err)
	}
	e, err := led.BeginPending(Entry{
		Source: SourceInbox, Src: filepath.Join(dir, "inbox", "skip.flac"), Dst: dst, Size: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := led.DiscardPending(e.ID); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(reopened.entries) != 0 {
		t.Fatalf("已丢弃的预写记录不应恢复：%+v", reopened.entries)
	}
}

func TestPendingJournalRecoverySurvivesFullLedgerTrim(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	fill := make([]Entry, 0, maxEntries)
	for i := 0; i < maxEntries; i++ {
		fill = append(fill, Entry{
			ID:     "old-" + string(rune('a'+i%26)) + "-" + itoaTest(i),
			Source: SourceInbox, Src: filepath.Join(dir, "inbox", "old.flac"),
			Dst: filepath.Join(dir, "lib", "old.flac"), Status: StatusPlaced,
		})
	}
	if _, err := led.AddMany(fill); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "lib", "recovered.flac")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	e, err := led.BeginPending(Entry{
		Source: SourceInbox, Src: filepath.Join(dir, "inbox", "recovered.flac"), Dst: dst, Size: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := reopened.FindByID(e.ID)
	if !ok {
		t.Fatal("满账本裁剪后仍应保留崩溃恢复的待核对记录")
	}
	if got.Status != StatusUnknown {
		t.Fatalf("恢复记录状态应为 unknown，实际 %q", got.Status)
	}
	if len(reopened.entries) != maxEntries {
		t.Fatalf("账本应仍限制在 %d 条，实际 %d", maxEntries, len(reopened.entries))
	}
}

func itoaTest(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

func hasNoteCode(parts []NotePart, code string) bool {
	for _, p := range parts {
		if p.Code == code {
			return true
		}
	}
	return false
}
