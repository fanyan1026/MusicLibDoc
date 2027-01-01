package jobs

// 整理任务与预写日志联动：落位后批量提交前日志保留，提交成功后清理。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
	"github.com/fanyan1026/MusicLibDoc/internal/storage"
)

func TestOrganizeRunOneWritesAndCommitsPendingJournal(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "inbox", "song.wav")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeTestWAV(src, 1); err != nil {
		t.Fatal(err)
	}
	dstDir := filepath.Join(root, "lib", "歌手", "专辑")
	dst := filepath.Join(dstDir, "01 - song.wav")
	ledDir := t.TempDir()
	led, err := intake.Open(ledDir)
	if err != nil {
		t.Fatal(err)
	}
	r := &organizeRun{j: &Job{ID: "job-journal"}, root: root, ledgerRef: led}
	it := organize.Item{Src: src, DstDir: dstDir, Dst: dst, DstName: "01 - song.wav"}
	r.runOne(it)
	if len(r.pending) != 1 {
		t.Fatalf("应有一首等待批量记账：pending=%d sum=%+v", len(r.pending), r.sum)
	}
	journal := filepath.Join(ledDir, "intake.json.pending")
	if _, err := os.Stat(journal); err != nil {
		t.Fatalf("落位后、批量提交前应保留预写日志：%v", err)
	}
	// 整理任务必须开启 ComputeHash，落位后内存条目带内容哈希，flush 时随 settle 落日志。
	wantHash, err := storage.SHA256File(dst)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.pending) != 1 || r.pending[0].out.Hash != wantHash || r.pending[0].entry.Hash != wantHash {
		t.Fatalf("落位结果应带完整内容哈希：%+v", r.pending)
	}
	r.flushLedger()
	if len(r.pending) != 0 || r.ledgerFailed != 0 {
		t.Fatalf("批量记账应完成：pending=%d failed=%d", len(r.pending), r.ledgerFailed)
	}
	if _, err := os.Stat(journal); !os.IsNotExist(err) {
		t.Fatalf("提交成功后应清理预写日志：%v", err)
	}
	entries := led.List(0, intake.SourceInbox, intake.StatusPlaced)
	if len(entries) != 1 || entries[0].Dst != dst {
		t.Fatalf("账本应有一条 placed 记录：%+v", entries)
	}
}

func TestOrganizeRunOneDiscardsJournalForSkippedItem(t *testing.T) {
	root := t.TempDir()
	ledDir := t.TempDir()
	led, err := intake.Open(ledDir)
	if err != nil {
		t.Fatal(err)
	}
	dstDir := filepath.Join(root, "lib")
	dst := filepath.Join(dstDir, "missing.wav")
	r := &organizeRun{j: &Job{ID: "job-skip"}, root: root, ledgerRef: led}
	r.runOne(organize.Item{
		Src: filepath.Join(root, "inbox", "missing.wav"), DstDir: dstDir, Dst: dst, DstName: "missing.wav",
	})
	if len(r.pending) != 0 {
		t.Fatalf("跳过项不应进入待提交列表：%+v", r.pending)
	}
	if _, err := os.Stat(filepath.Join(ledDir, "intake.json.pending")); !os.IsNotExist(err) {
		t.Fatalf("跳过项应清掉自己的预写日志：%v", err)
	}
	if entries := led.List(0, "", ""); len(entries) != 0 {
		t.Fatalf("跳过项不应写入账本：%+v", entries)
	}
}

// 覆盖入库结果不明且目标可能已发布：预写日志不能丢弃，必须落一条 unknown
// 并同时作废旧账本里同目标的活跃记录，避免撤销旧记录把新文件搬走。
func TestOrganizeRunOneUnknownMayBeNewSupersedesOldRecord(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "inbox", "song.wav")
	dstDir := filepath.Join(root, "lib", "专辑")
	dst := filepath.Join(dstDir, "01 - song.wav")
	for _, p := range []string{filepath.Dir(src), dstDir} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(src, []byte("new-song"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old-song"), 0o644); err != nil {
		t.Fatal(err)
	}
	ledDir := t.TempDir()
	led, err := intake.Open(ledDir)
	if err != nil {
		t.Fatal(err)
	}
	old, err := led.Add(intake.Entry{
		Source: intake.SourceInbox, Src: filepath.Join(root, "inbox", "old.wav"),
		Dst: dst, Size: int64(len("old-song")), Status: intake.StatusPlaced,
	})
	if err != nil {
		t.Fatal(err)
	}

	oldExec := organizeExecuteItem
	t.Cleanup(func() { organizeExecuteItem = oldExec })
	organizeExecuteItem = func(it organize.Item, _ organize.ExecOptions) organize.Outcome {
		// 模拟新文件已就位但发布结果不明。
		if err := os.WriteFile(it.Dst, []byte("new-song"), 0o644); err != nil {
			t.Fatalf("write new target: %v", err)
		}
		out := organize.Outcome{Item: it, Status: organize.ExecUnknown, TargetMayBeNew: true}
		out.AddNote("organize_commit_exists_unknown", "提交时目标已存在，结果不明", nil)
		return out
	}
	r := &organizeRun{j: &Job{ID: "job-unknown"}, root: root, ledgerRef: led}
	r.runOne(organize.Item{
		Src: src, DstDir: dstDir, Dst: dst, DstName: "01 - song.wav",
		Conflict: "exists", Verdict: "replace",
	})
	if r.ledgerFailed != 0 || len(r.pending) != 0 {
		t.Fatalf("unknown 应直接落账并清理预写日志：failed=%d pending=%d", r.ledgerFailed, len(r.pending))
	}
	if _, err := os.Stat(filepath.Join(ledDir, "intake.json.pending")); !os.IsNotExist(err) {
		t.Fatalf("unknown 已落账后预写日志应清理：%v", err)
	}
	if got, _ := led.FindByID(old.ID); got.Status != intake.StatusSuperseded {
		t.Fatalf("同目标旧记录必须作废：%+v", got)
	}
	unknowns := led.List(0, intake.SourceInbox, intake.StatusUnknown)
	if len(unknowns) != 1 || unknowns[0].Dst != dst || unknowns[0].ID == old.ID {
		t.Fatalf("同目标应只保留新的待核对记录：%+v", unknowns)
	}
	wantHash, err := intake.HashFile(dst)
	if err != nil || wantHash == "" {
		t.Fatalf("准备目标哈希失败：%q err=%v", wantHash, err)
	}
	if unknowns[0].Hash != wantHash || unknowns[0].DstHash != wantHash {
		t.Fatalf("整理待核对记录应带目标哈希：Hash=%q DstHash=%q want=%q", unknowns[0].Hash, unknowns[0].DstHash, wantHash)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "new-song" {
		t.Fatalf("新文件应保持原样：%q err=%v", got, err)
	}
}

// 结果不明但目标未发生变化（未发布）：丢弃预写日志，不登记待核对也不动旧记录。
func TestOrganizeRunOneUnknownTargetUnchangedDiscardsJournal(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "inbox", "song.wav")
	dstDir := filepath.Join(root, "lib")
	dst := filepath.Join(dstDir, "song.wav")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("song"), 0o644); err != nil {
		t.Fatal(err)
	}
	ledDir := t.TempDir()
	led, err := intake.Open(ledDir)
	if err != nil {
		t.Fatal(err)
	}
	oldExec := organizeExecuteItem
	t.Cleanup(func() { organizeExecuteItem = oldExec })
	organizeExecuteItem = func(it organize.Item, _ organize.ExecOptions) organize.Outcome {
		out := organize.Outcome{Item: it, Status: organize.ExecUnknown}
		out.AddNote("organize_src_changed", "源文件在复制期间变化", nil)
		return out
	}
	r := &organizeRun{j: &Job{ID: "job-unknown-unchanged"}, root: root, ledgerRef: led}
	r.runOne(organize.Item{Src: src, DstDir: dstDir, Dst: dst, DstName: "song.wav"})
	if _, err := os.Stat(filepath.Join(ledDir, "intake.json.pending")); !os.IsNotExist(err) {
		t.Fatalf("目标未变化的 unknown 应清理预写日志：%v", err)
	}
	if entries := led.List(0, "", ""); len(entries) != 0 {
		t.Fatalf("目标未变化不应写账本：%+v", entries)
	}
}

// 批预写：整批 begin 在执行第一项前一次写好，无随行文件时成功项不再逐首 settle。
func TestOrganizeRunItemsBatchPreWritesBeginsOnce(t *testing.T) {
	root := t.TempDir()
	inbox := filepath.Join(root, "inbox")
	lib := filepath.Join(root, "lib")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(lib, 0o755); err != nil {
		t.Fatal(err)
	}
	var items []organize.Item
	for _, name := range []string{"a.wav", "b.wav", "c.wav"} {
		src := filepath.Join(inbox, name)
		if err := os.WriteFile(src, []byte("song-"+name), 0o644); err != nil {
			t.Fatal(err)
		}
		items = append(items, organize.Item{
			Src: src, DstDir: lib, Dst: filepath.Join(lib, name), DstName: name,
		})
	}
	ledDir := t.TempDir()
	led, err := intake.Open(ledDir)
	if err != nil {
		t.Fatal(err)
	}
	oldExec := organizeExecuteItem
	t.Cleanup(func() { organizeExecuteItem = oldExec })
	seenLines := -1
	organizeExecuteItem = func(it organize.Item, _ organize.ExecOptions) organize.Outcome {
		raw, rerr := os.ReadFile(filepath.Join(ledDir, "intake.json.pending"))
		if rerr != nil {
			t.Fatalf("执行前应有预写日志：%v", rerr)
		}
		seenLines = strings.Count(string(raw), "\n")
		if err := os.WriteFile(it.Dst, []byte("placed"), 0o644); err != nil {
			t.Fatalf("write placed: %v", err)
		}
		return organize.Outcome{Item: it, Status: organize.ExecPlaced}
	}
	j := newTestJob()
	r := &organizeRun{j: j, root: root, items: items}
	r.runItems(led)
	if seenLines != 3 {
		t.Fatalf("批预写应在首项执行前写入整批 3 条 begin，实际 %d 行", seenLines)
	}
	if r.sum.Placed != 3 || len(r.pending) != 0 {
		t.Fatalf("三项应全部落位记账：placed=%d pending=%d", r.sum.Placed, len(r.pending))
	}
	if entries := led.List(0, intake.SourceInbox, intake.StatusPlaced); len(entries) != 3 {
		t.Fatalf("账本应有 3 条 placed：%+v", entries)
	}
	if _, err := os.Stat(filepath.Join(ledDir, "intake.json.pending")); !os.IsNotExist(err) {
		t.Fatalf("全部提交后应清理预写日志：%v", err)
	}
}

// 批内取消：未执行的预写项统一丢弃，不落位也不留日志。
func TestOrganizeRunItemsCancelDiscardsUnexecutedPrepared(t *testing.T) {
	root := t.TempDir()
	inbox := filepath.Join(root, "inbox")
	lib := filepath.Join(root, "lib")
	for _, p := range []string{inbox, lib} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var items []organize.Item
	for _, name := range []string{"a.wav", "b.wav", "c.wav"} {
		src := filepath.Join(inbox, name)
		if err := os.WriteFile(src, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
		items = append(items, organize.Item{
			Src: src, DstDir: lib, Dst: filepath.Join(lib, name), DstName: name,
		})
	}
	ledDir := t.TempDir()
	led, err := intake.Open(ledDir)
	if err != nil {
		t.Fatal(err)
	}
	j := newTestJob()
	calls := 0
	oldExec := organizeExecuteItem
	t.Cleanup(func() { organizeExecuteItem = oldExec })
	organizeExecuteItem = func(it organize.Item, _ organize.ExecOptions) organize.Outcome {
		calls++
		if err := os.WriteFile(it.Dst, []byte("placed"), 0o644); err != nil {
			t.Fatalf("write placed: %v", err)
		}
		j.RequestCancel()
		return organize.Outcome{Item: it, Status: organize.ExecPlaced}
	}
	r := &organizeRun{j: j, root: root, items: items}
	r.runItems(led)
	if calls != 1 || r.sum.Placed != 1 || !r.cancelled {
		t.Fatalf("取消后应只执行 1 项并标记取消：calls=%d placed=%d cancelled=%v", calls, r.sum.Placed, r.cancelled)
	}
	if _, err := os.Stat(filepath.Join(ledDir, "intake.json.pending")); !os.IsNotExist(err) {
		t.Fatalf("取消后未执行项的预写日志应收口干净：%v", err)
	}
	if entries := led.List(0, intake.SourceInbox, intake.StatusPlaced); len(entries) != 1 {
		t.Fatalf("只应记账已落位的 1 条：%+v", entries)
	}
	for _, name := range []string{"b.wav", "c.wav"} {
		if _, err := os.Stat(filepath.Join(lib, name)); !os.IsNotExist(err) {
			t.Fatalf("未执行项不应落位：%s", name)
		}
	}
}

// 批量写账本失败：本批文件已落位但账本写盘失败，预写日志保留，重开后恢复为待核对。
func TestOrganizeRunItemsLedgerFailureKeepsJournalForRecovery(t *testing.T) {
	root := t.TempDir()
	inbox := filepath.Join(root, "inbox")
	lib := filepath.Join(root, "lib")
	for _, p := range []string{inbox, lib} {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	src := filepath.Join(inbox, "a.wav")
	dst := filepath.Join(lib, "a.wav")
	if err := os.WriteFile(src, []byte("new-song"), 0o644); err != nil {
		t.Fatal(err)
	}
	ledDir := t.TempDir()
	led, err := intake.Open(ledDir)
	if err != nil {
		t.Fatal(err)
	}
	// 用目录占住 intake.json 路径，模拟账本写盘失败。
	_ = os.Remove(filepath.Join(ledDir, "intake.json"))
	if err := os.Mkdir(filepath.Join(ledDir, "intake.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldExec := organizeExecuteItem
	t.Cleanup(func() { organizeExecuteItem = oldExec })
	wantHash := strings.Repeat("a", 64)
	organizeExecuteItem = func(it organize.Item, _ organize.ExecOptions) organize.Outcome {
		if err := os.WriteFile(it.Dst, []byte("new-song"), 0o644); err != nil {
			t.Fatalf("write placed: %v", err)
		}
		if err := os.Remove(it.Src); err != nil {
			t.Fatalf("remove src: %v", err)
		}
		return organize.Outcome{Item: it, Status: organize.ExecPlaced, Hash: wantHash}
	}
	item := organize.Item{Src: src, DstDir: lib, Dst: dst, DstName: "a.wav"}
	r := &organizeRun{j: newTestJob(), root: root, items: []organize.Item{item}}
	r.runItems(led)
	if r.ledgerFailed != 1 || r.sum.Unknown != 1 {
		t.Fatalf("账本写盘失败应标 unknown 并计数：failed=%d unknown=%d", r.ledgerFailed, r.sum.Unknown)
	}
	journal := filepath.Join(ledDir, "intake.json.pending")
	raw, err := os.ReadFile(journal)
	if err != nil {
		t.Fatalf("账本写盘失败必须保留预写日志：%v", err)
	}
	if !strings.Contains(string(raw), `"op":"settle"`) || !strings.Contains(string(raw), `"hash":"`+wantHash+`"`) {
		t.Fatalf("预写日志 settle 行应带落位内容哈希：%s", raw)
	}
	// 内存账本里的新条目也不能仍是 placed。
	inMem := led.List(0, intake.SourceInbox, intake.StatusPlaced)
	if len(inMem) != 0 {
		t.Fatalf("写盘失败后内存条目不能继续可撤销：%+v", inMem)
	}
	// 恢复盘面后重开：日志里的已落位项应按待核对恢复，不能变 placed 或丢失。
	if err := os.RemoveAll(filepath.Join(ledDir, "intake.json")); err != nil {
		t.Fatal(err)
	}
	reopened, err := intake.Open(ledDir)
	if err != nil {
		t.Fatalf("重开恢复失败：%v", err)
	}
	got, found := reopened.FindByDst(dst)
	if !found || got.Status != intake.StatusUnknown || len(reopened.List(0, intake.SourceInbox, intake.StatusUnknown)) != 1 {
		t.Fatalf("重开应恢复为待核对 unknown 且可被跟踪：found=%v %+v", found, got)
	}
	if got.Hash != wantHash || got.DstHash != wantHash {
		t.Fatalf("崩溃恢复应保留 settle 写入的内容哈希：Hash=%q DstHash=%q", got.Hash, got.DstHash)
	}
	if _, err := os.Stat(journal); !os.IsNotExist(err) {
		t.Fatalf("恢复落盘后应清理预写日志：%v", err)
	}
}
