package intake

// 整理预写日志：落位前登记，批量提交后清理，崩溃后恢复为待核对。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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
	const wantHash = "hash-single-entry"
	if err := led.MarkPendingPlaced(e.ID, []string{sidecar}, wantHash); err != nil {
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
	if got.Hash != wantHash || got.DstHash != wantHash {
		t.Fatalf("单条 settle 也应持久化内容哈希：Hash=%q DstHash=%q", got.Hash, got.DstHash)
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

func TestPendingJournalRecoversSettleHashWithoutSidecars(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "lib", "a.flac")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	e, err := led.BeginPending(Entry{
		Source: SourceInbox, Src: filepath.Join(dir, "inbox", "a.flac"), Dst: dst, Size: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("song"), 0o644); err != nil {
		t.Fatal(err)
	}
	const wantHash = "s1:7336f61a00000000000000000000000000000000000000000000000000000000"
	// 无随行文件但带内容哈希时也必须写 settle 行，不能按无信息记录跳过。
	if err := led.MarkPendingPlacedBatch([]PendingSettle{{ID: e.ID, Hash: wantHash}}); err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(dir, "intake.json.pending")
	raw, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"op":"settle"`) || !strings.Contains(string(raw), `"hash":"`+wantHash+`"`) {
		t.Fatalf("settle 行应持久化内容哈希：%s", raw)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := reopened.FindByID(e.ID)
	if !ok {
		t.Fatal("崩溃后应恢复出记录")
	}
	if got.Hash != wantHash || got.DstHash != wantHash {
		t.Fatalf("恢复记录应带 settle 写入的内容哈希：Hash=%q DstHash=%q", got.Hash, got.DstHash)
	}
	if len(got.Sidecars) != 0 {
		t.Fatalf("恢复记录不应凭空带随行文件：%v", got.Sidecars)
	}
}

func TestPendingJournalDropsUnmovedEntry(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	// 父目录可访问且目标确实不存在：这是「确定未落位」的唯一安全判据。
	if err := os.MkdirAll(filepath.Join(dir, "lib"), 0o755); err != nil {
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

// 父目录不可访问（NAS 离线/尚未挂载）不能判成「未落位」丢弃：恢复要留下待核对记录。
func TestPendingJournalKeepsUncertainWhenParentAccessibleUnknown(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	e, err := led.BeginPending(Entry{
		Source: SourceInbox, Src: filepath.Join(dir, "inbox", "offline.flac"),
		Dst: filepath.Join(dir, "not-mounted", "lib", "offline.flac"), Size: 3, JobID: "job-offline",
	})
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatalf("父目录不可访问时打开恢复失败: %v", err)
	}
	got, ok := reopened.FindByID(e.ID)
	if !ok {
		t.Fatal("父目录不可访问时不能静默丢弃恢复记录")
	}
	if got.Status != StatusUnknown || !hasNoteCode(got.NoteParts, "intake_note_organize_recovered_uncertain") {
		t.Fatalf("应按无法确认恢复为待核对：status=%q parts=%+v", got.Status, got.NoteParts)
	}
	if _, err := os.Stat(filepath.Join(dir, "intake.json.pending")); !os.IsNotExist(err) {
		t.Fatalf("恢复记录已持久化后应清理日志：%v", err)
	}
}

// 预写后别的进程创建了同名目标：源文件还在且未变化，无法确认是本次落位还是并发写入。
func TestPendingJournalConcurrentTargetCreationIsUncertain(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "inbox", "race.flac")
	dst := filepath.Join(dir, "lib", "race.flac")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("source"), 0o644); err != nil {
		t.Fatal(err)
	}
	e, err := led.BeginPending(Entry{Source: SourceInbox, Src: src, Dst: dst, Size: 6, JobID: "job-race"})
	if err != nil {
		t.Fatal(err)
	}
	// 模拟另一进程在 BeginPending 之后、DiscardPending 之前创建了同名目标。
	if err := os.WriteFile(dst, []byte("someone-else"), 0o644); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := reopened.FindByID(e.ID)
	if !ok || got.Status != StatusUnknown {
		t.Fatalf("并发创建同名目标时应恢复为待核对（不自动提供撤销）：ok=%v %+v", ok, got)
	}
	if !hasNoteCode(got.NoteParts, "intake_note_organize_recovered_uncertain") {
		t.Fatalf("并发创建应标记为无法确认而非「文件已落位」：%+v", got.NoteParts)
	}
}

// 崩溃恢复出的新待核对条目必须作废旧账本里同目标的活跃记录，否则撤销旧记录
// 会搬走已经被新文件覆盖的目标。
func TestPendingJournalRecoverySupersedesOldActiveRecord(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "lib", "song.flac")
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old-file"), 0o644); err != nil {
		t.Fatal(err)
	}
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	old, err := led.Add(Entry{Source: SourceInbox, Src: filepath.Join(dir, "inbox", "old.flac"), Dst: dst, Size: 8, Status: StatusPlaced})
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "inbox", "new.flac")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("new-file-longer"), 0o644); err != nil {
		t.Fatal(err)
	}
	e, err := led.BeginPending(Entry{Source: SourceInbox, Src: src, Dst: dst, Size: 15, JobID: "job-overwrite"})
	if err != nil {
		t.Fatal(err)
	}
	// 模拟覆盖落位完成且删源，然后崩溃在批量写账本之前。
	if err := os.WriteFile(dst, []byte("new-file-longer"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(src); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	gotNew, ok := reopened.FindByID(e.ID)
	if !ok || gotNew.Status != StatusUnknown {
		t.Fatalf("新落位记录应恢复为待核对：ok=%v %+v", ok, gotNew)
	}
	gotOld, ok := reopened.FindByID(old.ID)
	if !ok || gotOld.Status != StatusSuperseded {
		t.Fatalf("同目标旧活跃记录必须被作废，实际 ok=%v status=%q", ok, gotOld.Status)
	}
	active, found := reopened.FindByID(e.ID)
	if !found || active.Status != StatusUnknown || active.Dst != dst {
		t.Fatalf("恢复出的同目标待核对记录应可查：found=%v %+v", found, active)
	}
	// 同目标不能再有活跃的 placed/scanned 记录。
	for _, entry := range reopened.List(0, "", "") {
		if sameDstPath(entry.Dst, dst) && (entry.Status == StatusPlaced || entry.Status == StatusScanned) {
			t.Fatalf("同目标不应残留活跃记录：%+v", entry)
		}
	}
}

// 一批预写只写一次日志文件；落位后即使没有随行文件，MarkPendingPlaced 也要写
// 带 sidecars_set:true 的 settle 行，明确表达“没有随行文件”。
func TestBeginPendingBatchWritesBeginsOnceAndSettlesSidecarsExplicitly(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	var entries []Entry
	for i := 0; i < 3; i++ {
		entries = append(entries, Entry{
			Source: SourceInbox, Src: filepath.Join(dir, "inbox", "a.flac"),
			Dst: filepath.Join(dir, "lib", string(rune('a'+i))+".flac"), Status: StatusPlaced,
		})
	}
	out, err := led.BeginPendingBatch(entries)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 3 || out[0].ID == "" || out[1].ID == out[0].ID {
		t.Fatalf("批量预写应补齐唯一 ID：%+v", out)
	}
	journal := filepath.Join(dir, "intake.json.pending")
	raw, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(raw), "\n"); n != 3 {
		t.Fatalf("3 条 begin 应一次性写入 3 行，实际 %d 行", n)
	}
	if err := led.MarkPendingPlaced(out[0].ID, nil, ""); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(journal)
	if n := strings.Count(string(raw), "\n"); n != 4 {
		t.Fatalf("显式空随行文件也应追加 settle，实际 %d 行", n)
	}
	last := strings.TrimSpace(strings.Split(strings.TrimSpace(string(raw)), "\n")[3])
	if !strings.Contains(last, `"op":"settle"`) || !strings.Contains(last, `"sidecars_set":true`) {
		t.Fatalf("空随行文件 settle 行应显式带 sidecars_set:true：%s", last)
	}
	if err := led.MarkPendingPlaced(out[1].ID, []string{filepath.Join(dir, "lib", "b.lrc")}, ""); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(journal)
	if n := strings.Count(string(raw), "\n"); n != 5 {
		t.Fatalf("有随行文件应追加一条 settle，实际 %d 行", n)
	}
	if err := led.DiscardPendingMany([]string{out[0].ID, out[1].ID, out[2].ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(journal); !os.IsNotExist(err) {
		t.Fatalf("全部收口后应清理日志：%v", err)
	}
}

// 旧 settle 行没有 sidecars_set 字段时保留 begin 的随行文件；新版
// sidecars_set:true 且随行列表为空时清空，避免把“覆盖后没有随行文件”误留旧列表。
func TestPendingJournalSettleSidecarsSetMerge(t *testing.T) {
	setup := func(t *testing.T, dir string) (*Ledger, string, Entry) {
		t.Helper()
		led, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(dir, "lib", "a.flac")
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			t.Fatal(err)
		}
		sidecar := filepath.Join(dir, "lib", "a.lrc")
		e, err := led.BeginPending(Entry{
			Source: SourceInbox, Src: filepath.Join(dir, "inbox", "a.flac"), Dst: dst,
			Size: 4, Sidecars: []string{sidecar},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, []byte("song"), 0o644); err != nil {
			t.Fatal(err)
		}
		return led, sidecar, e
	}
	t.Run("legacy settle keeps begin sidecars", func(t *testing.T) {
		dir := t.TempDir()
		led, sidecar, e := setup(t, dir)
		if err := led.MarkPendingPlacedBatch([]PendingSettle{{ID: e.ID, Hash: "legacy-hash"}}); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "intake.json.pending"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), `"sidecars_set"`) {
			t.Fatalf("旧式 settle 行不应写 sidecars_set：%s", raw)
		}
		reopened, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := reopened.FindByID(e.ID)
		if !ok || len(got.Sidecars) != 1 || got.Sidecars[0] != sidecar {
			t.Fatalf("旧 settle 行应保留 begin 的随行文件：%+v", got)
		}
		if got.Hash != "legacy-hash" {
			t.Fatalf("旧 settle 行仍应合并内容哈希：%q", got.Hash)
		}
	})
	t.Run("explicit empty sidecars clears begin sidecars", func(t *testing.T) {
		dir := t.TempDir()
		led, _, e := setup(t, dir)
		if err := led.MarkPendingPlaced(e.ID, nil, "new-hash"); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "intake.json.pending"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"sidecars_set":true`) {
			t.Fatalf("新版 settle 行应显式带 sidecars_set:true：%s", raw)
		}
		reopened, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		got, ok := reopened.FindByID(e.ID)
		if !ok || len(got.Sidecars) != 0 {
			t.Fatalf("新 settle 明确空随行文件时应清空 begin 列表：%+v", got)
		}
		if got.Hash != "new-hash" {
			t.Fatalf("新 settle 应写入内容哈希：%q", got.Hash)
		}
	})
}

// 覆盖批次的新记录与旧记录作废在同一次保存里完成；写盘失败时内存也保持互斥。
func TestAddManyWithSupersedeAtomicAndFailSafe(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dstForTest(dir), "song.flac")
	old, err := led.Add(Entry{Source: SourceAuto, Src: "old-src", Dst: dst, Status: StatusPlaced})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := led.AddManyWithSupersede([]Entry{{Source: SourceInbox, Src: "new-src", Dst: dst, Status: StatusPlaced}}, []bool{true})
	if err != nil || len(saved) != 1 {
		t.Fatalf("覆盖批量写入失败：%v", err)
	}
	if gotOld, _ := led.FindByID(old.ID); gotOld.Status != StatusSuperseded {
		t.Fatalf("旧记录应作废：%+v", gotOld)
	}
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if gotOld, _ := reopened.FindByID(old.ID); gotOld.Status != StatusSuperseded {
		t.Fatalf("重开后旧记录应保持作废：%+v", gotOld)
	}

	// 写盘失败：新条目在内存降级 unknown，旧活跃记录也不能继续可撤销。
	old2, err := reopened.Add(Entry{Source: SourceAuto, Src: "old-src-2", Dst: dst + ".2", Status: StatusPlaced})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "intake.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "intake.json", "block"), 0o755); err != nil {
		t.Fatal(err)
	}
	failed, ferr := reopened.AddManyWithSupersede([]Entry{{Source: SourceInbox, Src: "new-src-2", Dst: dst + ".2", Status: StatusPlaced}}, []bool{true})
	if ferr == nil || len(failed) != 1 || failed[0].Status != StatusUnknown {
		t.Fatalf("写盘失败应返回 unknown：%+v err=%v", failed, ferr)
	}
	if gotOld, _ := reopened.FindByID(old2.ID); gotOld.Status != StatusSuperseded {
		t.Fatalf("即使写盘失败，内存里旧记录也必须失效以防撤销搬错文件：%+v", gotOld)
	}
}

func TestPendingJournalTreatsBlockedParentAsUncertain(t *testing.T) {
	dir := t.TempDir()
	block := filepath.Join(dir, "not-a-dir")
	if err := os.WriteFile(block, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	pe := pendingEntry{Entry: Entry{Dst: filepath.Join(block, "song.flac"), Src: filepath.Join(dir, "inbox", "song.flac")}}
	if got := classifyPendingPlacement(pe); got != pendingUncertain {
		t.Fatalf("父路径不是目录（ENOTDIR/不可访问）不能判未落位：%v", got)
	}
}

// RecordUnresolved 写盘失败时仍要在内存作废旧同目标记录，避免当前进程撤销搬错文件。
func TestRecordUnresolvedSaveFailureKeepsMutualExclusionInMemory(t *testing.T) {
	dir := t.TempDir()
	led, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "lib", "song.flac")
	old, err := led.Add(Entry{Source: SourceInbox, Src: "old", Dst: dst, Status: StatusPlaced})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "intake.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "intake.json", "block"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, rerr := led.RecordUnresolved(Entry{Source: SourceInbox, Src: "new", Dst: dst}, true)
	if rerr == nil || got.Status != StatusUnknown {
		t.Fatalf("写盘失败应返回 unknown：%+v err=%v", got, rerr)
	}
	if oldNow, _ := led.FindByID(old.ID); oldNow.Status != StatusSuperseded {
		t.Fatalf("写盘失败时内存旧记录也必须作废：%+v", oldNow)
	}
	if newNow, ok := led.FindByID(got.ID); !ok || newNow.Status != StatusUnknown {
		t.Fatalf("内存新记录应为待核对：ok=%v %+v", ok, newNow)
	}
}

func TestPendingJournalAppendsNewlineAfterTruncatedTail(t *testing.T) {
	dir := t.TempDir()
	led := &Ledger{dir: dir}
	path := led.pendingPath()
	partial := `{"op":"begin","pending":{"entry":`
	if err := os.WriteFile(path, []byte(partial), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := pendingRecord{Op: pendingOpDone, IDs: []string{"p1"}}
	if err := led.appendPendingRecordsLocked([]pendingRecord{rec}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	wantPrefix := partial + "\n"
	if !strings.HasPrefix(string(raw), wantPrefix) {
		t.Fatalf("追加前应先补换行，得到 %q", raw)
	}
	line := strings.TrimSuffix(strings.TrimPrefix(string(raw), wantPrefix), "\n")
	var got pendingRecord
	if err := json.Unmarshal([]byte(line), &got); err != nil {
		t.Fatalf("补换行后的新记录应独立成行可解析：%q err=%v", line, err)
	}
	if got.Op != pendingOpDone || len(got.IDs) != 1 || got.IDs[0] != "p1" {
		t.Fatalf("新记录解析不对：%+v", got)
	}
}

// 预写日志写失败时，内存 pending 不能被提前更新或删除，否则内存视图与磁盘日志不一致。
func TestPendingJournalFailureKeepsMemoryUnchanged(t *testing.T) {
	dir := t.TempDir()
	led := &Ledger{dir: filepath.Join(dir, "data")}
	e, err := led.BeginPending(Entry{Source: SourceInbox, Src: filepath.Join(dir, "src.flac"), Dst: filepath.Join(dir, "dst.flac"), Size: 3})
	if err != nil {
		t.Fatal(err)
	}
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	led.dir = blocker // 日志目录变成普通文件，追加和压缩都会失败
	wantSidecar := e.Dst + ".lrc"
	if err := led.MarkPendingPlaced(e.ID, []string{wantSidecar}, "h-new"); err == nil {
		t.Fatal("日志写失败应返回错误")
	}
	got := led.pending[e.ID]
	if len(got.Entry.Sidecars) != 0 || got.Entry.Hash != "" || got.Entry.DstHash != "" {
		t.Fatalf("settle 写盘失败不应提前改内存：%+v", got.Entry)
	}
	if err := led.DiscardPending(e.ID); err == nil {
		t.Fatal("done 写失败应返回错误")
	}
	if _, ok := led.pending[e.ID]; !ok {
		t.Fatal("done 写盘失败不应提前删除内存 pending")
	}
	if err := led.CommitPending([]string{e.ID}); err == nil {
		t.Fatal("commit 写失败应返回错误")
	}
	if _, ok := led.pending[e.ID]; !ok {
		t.Fatal("commit 写盘失败不应提前删除内存 pending")
	}
}

func dstForTest(dir string) string {
	return filepath.Join(dir, "lib")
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
