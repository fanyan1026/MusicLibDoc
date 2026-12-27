package main

// 启动核对与入库账本对账：账本已有目标就收口，别把已完成的操作报成半截。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fanyan1026/MusicLibDoc/internal/intake"
	"github.com/fanyan1026/MusicLibDoc/internal/intent"
	"github.com/fanyan1026/MusicLibDoc/internal/store"
)

func intentCheckSetup(t *testing.T) (root string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TRIM_PKGVAR", dir)
	store.InitPathsForTest()
	return dir
}

func TestLogUnfinishedIntentsSettlesWhenLedgerHasTarget(t *testing.T) {
	dir := intentCheckSetup(t)
	led, err := intake.Default()
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "music", "a.flac")
	if _, err := led.Add(intake.Entry{
		Source: intake.SourceInbox, Src: filepath.Join(dir, "inbox", "a.flac"), Dst: dst,
		Size: 8, Status: intake.StatusPlaced,
	}); err != nil {
		t.Fatal(err)
	}
	j, err := intent.Default()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := j.Begin(intent.KindOrganize, filepath.Join(dir, "inbox", "a.flac"), dst); err != nil {
		t.Fatal(err)
	}

	logUnfinishedIntents()

	left, err := j.Reconcile()
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Fatalf("账本已有该目标，不该再当成未完成：%+v", left)
	}
	store.SyncLogs()
	logText := readLog(t)
	if !strings.Contains(logText, "其实已完成") {
		t.Fatalf("应在日志里说明这次其实已完成：%s", logText)
	}
}

func TestLogUnfinishedIntentsWarnsWhenLedgerLacksTarget(t *testing.T) {
	dir := intentCheckSetup(t)
	if _, err := intake.Default(); err != nil {
		t.Fatal(err)
	}
	j, err := intent.Default()
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "music", "missing.flac")
	if _, err := j.Begin(intent.KindIntakeMove, filepath.Join(dir, "music", "old.flac"), dst); err != nil {
		t.Fatal(err)
	}

	logUnfinishedIntents()

	left, err := j.Reconcile()
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 || left[0].Kind != intent.KindIntakeMove {
		t.Fatalf("账本里没有该目标时应保留待核对记录：%+v", left)
	}
	store.SyncLogs()
	logText := readLog(t)
	if !strings.Contains(logText, "上次有未完成的改路径") {
		t.Fatalf("应告警说明哪次没走完：%s", logText)
	}
}

// 撤销成功（文件退回、账本已标 reverted）但意图日志的 done 没写成：启动对账要能
// 从账本认出它已完成，不能再按「未完成的撤销入库」反复告警。
func TestLogUnfinishedIntentsSettlesCompletedRevert(t *testing.T) {
	dir := intentCheckSetup(t)
	led, err := intake.Default()
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "inbox", "a.flac")
	dst := filepath.Join(dir, "music", "a.flac")
	e, err := led.Add(intake.Entry{Source: intake.SourceInbox, Src: src, Dst: dst, Size: 8, Status: intake.StatusPlaced})
	if err != nil {
		t.Fatal(err)
	}
	j, err := intent.Default()
	if err != nil {
		t.Fatal(err)
	}
	// 与 revertIntake 一致：先记意图（旧库内路径 → 退回的源路径），再动文件、写账本。
	if _, err := j.Begin(intent.KindIntakeRevert, dst, src); err != nil {
		t.Fatal(err)
	}
	if hit, serr := led.MarkReverted(e.ID, time.Now().Unix(), "已撤销", nil); !hit || serr != nil {
		t.Fatalf("模拟撤销落账失败：hit=%v err=%v", hit, serr)
	}

	logUnfinishedIntents()

	left, err := j.Reconcile()
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Fatalf("账本已记为已撤销，不该再当成未完成：%+v", left)
	}
	store.SyncLogs()
	if logText := readLog(t); !strings.Contains(logText, "其实已完成") {
		t.Fatalf("应在日志里说明这次其实已完成：%s", logText)
	}
}

// 撤销只走到一半（账本仍是 placed）时仍必须保留告警，不能因为 KindIntakeRevert
// 走了单独分支就一律当成已完成。
func TestLogUnfinishedIntentsKeepsIncompleteRevert(t *testing.T) {
	dir := intentCheckSetup(t)
	led, err := intake.Default()
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "inbox", "a.flac")
	dst := filepath.Join(dir, "music", "a.flac")
	if _, err := led.Add(intake.Entry{Source: intake.SourceInbox, Src: src, Dst: dst, Size: 8, Status: intake.StatusPlaced}); err != nil {
		t.Fatal(err)
	}
	j, err := intent.Default()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := j.Begin(intent.KindIntakeRevert, dst, src); err != nil {
		t.Fatal(err)
	}

	logUnfinishedIntents()

	left, err := j.Reconcile()
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 || left[0].Kind != intent.KindIntakeRevert {
		t.Fatalf("账本还没变成已撤销，应保留待核对记录：%+v", left)
	}
	store.SyncLogs()
	if logText := readLog(t); !strings.Contains(logText, "上次有未完成的撤销入库") {
		t.Fatalf("应告警说明撤销没走完：%s", logText)
	}
}

// 改路径的账本记录可能是已扫描收录状态（scanned），改完路径状态不变：
// 意图 done 丢了也要认出来，不能只认 placed。
func TestLogUnfinishedIntentsSettlesMovedScannedRecord(t *testing.T) {
	dir := intentCheckSetup(t)
	led, err := intake.Default()
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "inbox", "a.flac")
	oldDst := filepath.Join(dir, "music", "a.flac")
	newDst := filepath.Join(dir, "music", "b.flac")
	if _, err := led.Add(intake.Entry{Source: intake.SourceInbox, Src: src, Dst: newDst, Size: 8, Status: intake.StatusScanned}); err != nil {
		t.Fatal(err)
	}
	j, err := intent.Default()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := j.Begin(intent.KindIntakeMove, oldDst, newDst); err != nil {
		t.Fatal(err)
	}

	logUnfinishedIntents()

	left, err := j.Reconcile()
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Fatalf("账本已指向新路径（scanned），不该再当成未完成：%+v", left)
	}
	store.SyncLogs()
	if logText := readLog(t); !strings.Contains(logText, "其实已完成") {
		t.Fatalf("应在日志里说明这次其实已完成：%s", logText)
	}
}

func readLog(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(store.LogFile())
	if err != nil {
		t.Fatalf("读取日志失败：%v", err)
	}
	return string(b)
}
