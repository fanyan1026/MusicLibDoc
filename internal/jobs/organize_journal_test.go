package jobs

// 整理任务与预写日志联动：落位后批量提交前日志保留，提交成功后清理。

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/organize"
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
